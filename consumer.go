// Package rimnats provides a NATS client implementation with support for protobuf message handling.
// It simplifies the process of publishing and subscribing to messages using Protocol Buffers
// for message serialization and deserialization.
package rimnats

import (
	"context"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/proto"
)

// ProtoHandler is a function type that defines the signature for handling protobuf messages.
// It processes a decoded protobuf message along with its NATS message context and returns an error if processing fails.
type ProtoHandler func(ctx context.Context, msg proto.Message, m jetstream.Msg) error

// Subscriber interface defines the contract for types that can handle protobuf message subscriptions.
// It requires implementations to provide both the protobuf message type and a handler function.
type Subscriber interface {
	// ProtoMessage returns a new instance of the protobuf message type that this consumer handles
	ProtoMessage() proto.Message
	// Handler processes the received protobuf message and its associated NATS message
	Handler(ctx context.Context, msg proto.Message, m jetstream.Msg) error
}

// maxDeliveries is how often a message is delivered before it is given up on. With
// retryDelays that takes about a day, long enough for an outage to end.
const maxDeliveries = 50

// retryDelays are the waits before the next deliveries; the last one repeats.
var retryDelays = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute}

func retryDelay(delivered uint64) time.Duration {
	return retryDelays[min(max(delivered, 1), uint64(len(retryDelays)))-1]
}

func consumerConfig(subject, durable string) jetstream.ConsumerConfig {
	return jetstream.ConsumerConfig{
		Name:          durable,
		Durable:       durable,
		AckWait:       30 * time.Second,
		FilterSubject: subject,
		MaxDeliver:    maxDeliveries,
	}
}

// delayedMsg makes Nak wait before the message is delivered again. Handlers call
// Nak themselves, and a plain one brings the message back at once.
type delayedMsg struct {
	jetstream.Msg
	delivered uint64
}

func (m *delayedMsg) Nak() error { return m.NakWithDelay(retryDelay(m.delivered)) }

// handle decodes a message and passes it to the handler.
func (n *rimNats) handle(ctx context.Context, m jetstream.Msg, factory func() proto.Message, handler ProtoHandler) {
	message := &delayedMsg{Msg: m, delivered: 1}
	if metadata, err := m.Metadata(); err == nil {
		message.delivered = metadata.NumDelivered
	}

	msg := factory()
	err := proto.Unmarshal(m.Data(), msg)
	if err != nil {
		err = fmt.Errorf("failed to decode protobuf: %w", err)
	} else {
		err = handler(ctx, msg, message)
	}
	if err == nil {
		return
	}
	if message.delivered >= maxDeliveries {
		n.loggR.Error("🚨 [ rimnats ]: gave up on a message for %s after %d deliveries: %v", m.Subject(), message.delivered, err)
	} else if n.cfg.Debug {
		n.loggR.Info("🚨 [ rimnats ]: handler error: %v", err)
	}
	_ = message.Nak()
}

// Subscribe sets up a subscription to a NATS subject with protobuf message handling.
// It automatically decodes incoming messages using the provided protobuf message factory
// and processes them with the specified handler.
//
// Parameters:
//   - subject: The NATS subject to subscribe to
//   - stream: The stream name for the subscription (for JetStream persistence)
//   - durable: The durable name for the subscription (for JetStream persistence)
//   - factory: A function that creates new instances of the protobuf message type
//   - handler: A function that processes decoded protobuf messages
//   - opts: Optional subscription options that override the default settings
//
// Default behavior:
//   - Uses durable subscriptions for message persistence
//   - Requires manual message acknowledgment
//   - Sets a 30-second acknowledgment timeout
//   - Delivers a message that fails again after a delay that grows from a second
//     to half an hour, and gives up after about a day (maxDeliveries)
//
// Returns:
//   - error: Returns an error if the subscription setup fails
func (n *rimNats) Subscribe(
	ctx context.Context,
	subject string,
	stream string,
	durable string,
	factory func() proto.Message,
	handler ProtoHandler,
	opts ...jetstream.PullConsumeOpt,
) error {
	jetStream, err := n.js.Stream(ctx, stream)
	if err != nil {
		return err
	}

	consumer, err := jetStream.CreateOrUpdateConsumer(ctx, consumerConfig(subject, durable))
	if err != nil {
		n.loggR.Error("🚨 [ rimnats ]: failed to create consumer: %v", err)
		return err
	}

	// Subscribe to the subject with the provided options
	_, err = consumer.Consume(func(m jetstream.Msg) {
		n.handle(ctx, m, factory, handler)
	}, opts...)

	if err != nil {
		if n.cfg.Debug {
			n.loggR.Info("❌ [ rimnats ]: failed to subscribe to subject: %s: %v", subject, err)
		}
		return err
	}

	if n.cfg.Debug {
		n.loggR.Info("🚀 [ rimnats ]: successfully subscribed to subject: %s", subject)
	}

	return err
}
