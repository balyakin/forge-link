package adapters

import (
	"context"
	"errors"

	"forgelink/internal/config"
)

type Fake struct{}

func (Fake) Name() string { return "fake" }

func (Fake) ValidateDestination(dest config.Destination) error { return nil }

func (Fake) Trigger(ctx context.Context, input TriggerInput) (TriggerResult, error) {
	if input.Destination.Headers["X-ForgeLink-Fake-Fail"] == "true" {
		return TriggerResult{}, errors.New("fake adapter forced failure")
	}
	return TriggerResult{
		ExternalID:      "fake-" + input.Destination.ID,
		RequestSummary:  map[string]any{"adapter": "fake"},
		ResponseSummary: map[string]any{"status": 200},
		StatusSemantics: "trigger_accepted",
	}, nil
}
