package handler

import (
	"encoding/json"
	"log/slog"

	"github.com/nats-io/nats.go"
)

// BillingNATSHandler listens to NATS and responds to billing aggregation requests.
type BillingNATSHandler struct {
	logger *slog.Logger
	nc     *nats.Conn
	prefix string
}

// NewBillingNATSHandler creates a new handler.
func NewBillingNATSHandler(logger *slog.Logger, nc *nats.Conn, prefix string) *BillingNATSHandler {
	return &BillingNATSHandler{
		logger: logger,
		nc:     nc,
		prefix: prefix,
	}
}

// Start subscribes to the JetStream billing request subject.
func (h *BillingNATSHandler) Start() error {

	js, err := h.nc.JetStream()
	if err != nil {
		return err
	}

	subject := h.prefix + ".*.metrics.usage"
	h.logger.Info("JetStream billing requests", "subject", subject)

	_, err = js.QueueSubscribe(
		subject,
		"USAGE_METRICS",
		h.handleBillingRequest,
		nats.Durable("metrics-billing-request"),
		nats.ManualAck(),
		nats.AckExplicit(),
	)
	if err != nil {
		return err
	}
	h.logger.Info("subscribed to JetStream billing requests", "subject", subject)
	return nil
}

func (h *BillingNATSHandler) handleBillingRequest(msg *nats.Msg) {
	h.logger.Info("received billing request", "subject", msg.Subject, "payload", string(msg.Data))
	if msg.Reply == "" {
		h.logger.Warn("billing request received without reply subject")
		if err := msg.Ack(); err != nil {
			h.logger.Error("failed to acknowledge billing request", "error", err)
		}
		return
	}

	response := struct {
		Period   string  `json:"period"`
		Currency string  `json:"currency"`
		Total    float64 `json:"total"`
		Services []struct {
			Name  string  `json:"name"`
			Total float64 `json:"total"`
		} `json:"services"`
	}{
		Period:   "current-month",
		Currency: "USD",
		Total:    42.50,
		Services: []struct {
			Name  string  `json:"name"`
			Total float64 `json:"total"`
		}{
			{Name: "ec2", Total: 24.00},
			{Name: "s3", Total: 8.50},
			{Name: "rds", Total: 10.00},
		},
	}

	payload, err := json.Marshal(response)
	if err != nil {
		h.logger.Error("failed to encode dummy billing response", "error", err)
		if nackErr := msg.Nak(); nackErr != nil {
			h.logger.Error("failed to negatively acknowledge billing request", "error", nackErr)
		}
		return
	}

	if err := msg.Respond(payload); err != nil {
		h.logger.Error("failed to respond to billing request", "error", err)
		if nackErr := msg.Nak(); nackErr != nil {
			h.logger.Error("failed to negatively acknowledge billing request", "error", nackErr)
		}
		return
	}
	if err := msg.Ack(); err != nil {
		h.logger.Error("failed to acknowledge billing request", "error", err)
	}
}
