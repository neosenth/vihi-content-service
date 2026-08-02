package events

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

type Publisher struct {
	nc                  *nats.Conn
	js                  nats.JetStreamContext
	lifecycleSubject    string
	localizationSubject string
}

type CloudEventEnvelope struct {
	SpecVersion string          `json:"specversion"`
	Type        string          `json:"type"`
	Source      string          `json:"source"`
	ID          string          `json:"id"`
	Time        time.Time       `json:"time"`
	Data        json.RawMessage `json:"data"`
}

func NewPublisher(servers []string, authToken, lifecycleSubject, localizationSubject string) (*Publisher, error) {
	if len(servers) == 0 {
		return &Publisher{}, nil
	}
	natsOpts := []nats.Option{nats.Name("vihi-content-service-publisher")}
	if token := strings.TrimSpace(authToken); token != "" {
		natsOpts = append(natsOpts, nats.Token(token))
	}
	nc, err := nats.Connect(strings.Join(servers, ","), natsOpts...)
	if err != nil {
		return nil, fmt.Errorf("connect nats: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("jetstream context: %w", err)
	}
	return &Publisher{nc: nc, js: js, lifecycleSubject: lifecycleSubject, localizationSubject: localizationSubject}, nil
}

func (p *Publisher) Enabled() bool {
	return p != nil && p.js != nil && (strings.TrimSpace(p.lifecycleSubject) != "" || strings.TrimSpace(p.localizationSubject) != "")
}

func (p *Publisher) Close() error {
	if p == nil || p.nc == nil {
		return nil
	}
	p.nc.Close()
	return nil
}

func (p *Publisher) PublishLifecycleEvent(ctx context.Context, eventID, eventType string, payload json.RawMessage) error {
	if !p.Enabled() {
		return nil
	}
	ce := CloudEventEnvelope{
		SpecVersion: "1.0",
		Type:        eventType,
		Source:      "/services/content-service",
		ID:          eventID,
		Time:        time.Now(),
		Data:        payload,
	}
	body, err := json.Marshal(ce)
	if err != nil {
		return fmt.Errorf("marshal content cloudevent: %w", err)
	}
	msg := &nats.Msg{
		Subject: p.subjectFor(eventType),
		Data:    body,
		Header: nats.Header{
			"Nats-Msg-Id": []string{eventID},
		},
	}
	if _, err := p.js.PublishMsg(msg, nats.Context(ctx)); err != nil {
		return fmt.Errorf("publish content lifecycle event: %w", err)
	}
	return nil
}

func (p *Publisher) subjectFor(eventType string) string {
	if strings.HasPrefix(eventType, "vihi.localization.") && strings.TrimSpace(p.localizationSubject) != "" {
		return p.localizationSubject
	}
	return p.lifecycleSubject
}
