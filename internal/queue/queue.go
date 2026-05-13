package queue

import "forgelink/internal/domain"

const (
	DeliveryPending    = domain.DeliveryPending
	DeliveryRunning    = domain.DeliveryRunning
	DeliverySucceeded  = domain.DeliverySucceeded
	DeliveryFailed     = domain.DeliveryFailed
	DeliveryDeadLetter = domain.DeliveryDeadLetter
	DeliverySkipped    = domain.DeliverySkipped

	AttemptRunning   = domain.AttemptRunning
	AttemptSucceeded = domain.AttemptSucceeded
	AttemptFailed    = domain.AttemptFailed
	AttemptTimeout   = domain.AttemptTimeout
	AttemptCanceled  = domain.AttemptCanceled
)

type Delivery = domain.Delivery
type Attempt = domain.Attempt
type DeliveryTransition = domain.DeliveryTransition

func ValidateDeliveryTransition(from, to string) error {
	return domain.ValidateDeliveryTransition(from, to)
}

func ValidateAttemptTransition(from, to string) error {
	return domain.ValidateAttemptTransition(from, to)
}
