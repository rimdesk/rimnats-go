package rimnats

import (
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func optionsOf(t *testing.T, client Client) nats.Options {
	t.Helper()
	options := nats.GetDefaultOptions()
	for _, option := range client.(*rimNats).cfg.Opts {
		if err := option(&options); err != nil {
			t.Fatal(err)
		}
	}
	return options
}

func TestTheConnectionIsNeverGivenUp(t *testing.T) {
	t.Setenv("RIMNATS.CLIENT", "sale")
	for value, wait := range map[string]time.Duration{"": 5 * time.Second, "7": 7 * time.Second, "0": 5 * time.Second, "soon": 5 * time.Second} {
		t.Setenv("RIMNATS.MAX_RECONNECT_WAIT", value)
		options := optionsOf(t, New("nats://localhost:4222"))
		if options.MaxReconnect != -1 || options.ReconnectWait != wait || options.Name != "sale" {
			t.Errorf("%q: %d attempts, %s between them, name %q", value, options.MaxReconnect, options.ReconnectWait, options.Name)
		}
		if options.DisconnectedErrCB == nil || options.ReconnectedCB == nil {
			t.Errorf("%q: outages are not logged", value)
		}
	}
}

func TestOptionsOfTheServiceTakePrecedence(t *testing.T) {
	options := optionsOf(t, New("nats://localhost:4222", nats.Name("own"), nats.MaxReconnects(3)))
	if options.Name != "own" || options.MaxReconnect != 3 || options.ReconnectWait != 5*time.Second {
		t.Errorf("name %q, %d attempts, %s between them", options.Name, options.MaxReconnect, options.ReconnectWait)
	}
}
