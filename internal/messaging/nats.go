package messaging

import (
	"fmt"
	"log"
	"time"

	"github.com/nats-io/nats.go"
)

// Client wraps the service's NATS connection.
type Client struct {
	Conn *nats.Conn
}

// NewClient connects to NATS with optional user/password credentials.
func NewClient(url, user, password string) (*Client, error) {
	opts := []nats.Option{
		nats.Name("metrics-ingestion-service"),
		nats.Timeout(5 * time.Second),
		nats.ReconnectWait(2 * time.Second),
		nats.MaxReconnects(-1),
		nats.RetryOnFailedConnect(true),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			log.Printf("[NATS] disconnected: %v", err)
		}),
		nats.ReconnectHandler(func(nc *nats.Conn) {
			log.Printf("[NATS] reconnected to %s", nc.ConnectedUrl())
		}),
	}

	if user != "" && password != "" {
		opts = append(opts, nats.UserInfo(user, password))
	}

	nc, err := nats.Connect(url, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to NATS at %s: %w", url, err)
	}

	if nc.IsConnected() {
		log.Printf("[NATS] connected to %s", nc.ConnectedUrl())
	} else {
		log.Printf("[NATS] unavailable at startup; retrying in background")
	}
	return &Client{Conn: nc}, nil
}

// Close drains and closes the NATS connection gracefully.
func (c *Client) Close() {
	if c.Conn != nil {
		_ = c.Conn.Drain()
		c.Conn.Close()
		log.Println("[NATS] connection closed")
	}
}
