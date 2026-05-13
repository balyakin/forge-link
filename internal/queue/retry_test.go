package queue

import "testing"

func TestDeliveryTransitionValidation(t *testing.T) {
	if err := ValidateDeliveryTransition(DeliveryPending, DeliveryRunning); err != nil {
		t.Fatal(err)
	}
	if err := ValidateDeliveryTransition(DeliverySucceeded, DeliveryRunning); err == nil {
		t.Fatal("expected invalid transition")
	}
}
