package messaging

import (
	"fmt"
	"log"

	"github.com/nats-io/nats.go"
)

type UsageConsumer struct {
	JS nats.JetStreamContext
}

// NewUsageConsumer initializes a JetStream context.
func NewUsageConsumer(client *Client) (*UsageConsumer, error) {
	js, err := client.Conn.JetStream()
	if err != nil {
		return nil, fmt.Errorf("failed to initialize JetStream: %w", err)
	}

	return &UsageConsumer{
		JS: js,
	}, nil
}

// Subscribe listens to a JetStream subject.
func (c *UsageConsumer) Subscribe(
	subject string,
	durable string,
) error {

	_, err := c.JS.QueueSubscribe(
		subject,
		"billing-service",
		func(msg *nats.Msg) {

			log.Printf(
				"[BILLING] Received event | Subject: %s | Payload: %s",
				msg.Subject,
				string(msg.Data),
			)

			// Acknowledge after processing.
			if err := msg.Ack(); err != nil {
				log.Printf("[BILLING] Failed to acknowledge message: %v", err)
			}
		},
		nats.Durable(durable),
		nats.ManualAck(),
		nats.AckExplicit(),
	)

	if err != nil {
		return fmt.Errorf(
			"failed to subscribe to %s: %w",
			subject,
			err,
		)
	}

	log.Printf("[BILLING] Subscribed to %s (durable: %s)", subject, durable)

	return nil
}
