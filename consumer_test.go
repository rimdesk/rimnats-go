package rimnats

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/beego/beego/v2/core/logs"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type fakeMsg struct {
	jetstream.Msg
	data      []byte
	delivered uint64
	delays    []time.Duration
	acks      int
}

func (m *fakeMsg) Data() []byte    { return m.data }
func (m *fakeMsg) Subject() string { return "test" }
func (m *fakeMsg) Ack() error      { m.acks++; return nil }
func (m *fakeMsg) Nak() error      { return m.NakWithDelay(0) }
func (m *fakeMsg) NakWithDelay(delay time.Duration) error {
	m.delays = append(m.delays, delay)
	return nil
}
func (m *fakeMsg) Metadata() (*jetstream.MsgMetadata, error) {
	return &jetstream.MsgMetadata{NumDelivered: m.delivered}, nil
}

func TestRetriesWaitLongerEachTime(t *testing.T) {
	n := &rimNats{cfg: &nexorConfig{}, loggR: logs.NewLogger()}
	factory := func() proto.Message { return &wrapperspb.StringValue{} }
	good, _ := proto.Marshal(wrapperspb.String("hello"))
	fails := func(context.Context, proto.Message, jetstream.Msg) error { return errors.New("failed") }
	for name, test := range map[string]struct {
		data      []byte
		delivered uint64
		handler   ProtoHandler
		want      time.Duration
	}{
		"first failure":      {good, 1, fails, time.Second},
		"third failure":      {good, 3, fails, 30 * time.Second},
		"many failures":      {good, 40, fails, 30 * time.Minute},
		"handler refuses it": {good, 2, func(_ context.Context, _ proto.Message, m jetstream.Msg) error { return m.Nak() }, 5 * time.Second},
		"unreadable":         {[]byte{0xff}, 1, nil, time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			message := &fakeMsg{data: test.data, delivered: test.delivered}
			n.handle(context.Background(), message, factory, test.handler)
			if len(message.delays) != 1 || message.delays[0] != test.want {
				t.Fatalf("got delays %v, want %v", message.delays, test.want)
			}
		})
	}

	message := &fakeMsg{data: good, delivered: 1}
	n.handle(context.Background(), message, factory, func(_ context.Context, got proto.Message, m jetstream.Msg) error {
		if got.(*wrapperspb.StringValue).GetValue() != "hello" {
			t.Errorf("got %v", got)
		}
		return m.Ack()
	})
	if message.acks != 1 || len(message.delays) != 0 {
		t.Fatalf("got %d acks and delays %v", message.acks, message.delays)
	}
}

func TestDeliveriesAreLimited(t *testing.T) {
	config := consumerConfig("subject", "durable")
	if config.MaxDeliver != maxDeliveries || config.Durable != "durable" || config.FilterSubject != "subject" || config.AckWait != 30*time.Second {
		t.Fatalf("got %+v", config)
	}
	var total time.Duration
	for delivered := uint64(1); delivered < maxDeliveries; delivered++ {
		total += retryDelay(delivered)
	}
	if total < 20*time.Hour || total > 30*time.Hour {
		t.Fatalf("retries last %v, want about a day", total)
	}
}
