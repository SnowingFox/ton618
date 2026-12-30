package protocol

// MessageDelivery says whether the agent has a message (turns.delivery, TON-635). "" = not known: an older server ran the turn.
type MessageDelivery string

const (
	// DeliveryPending: the agent has not confirmed it. After the end of its turn that means that it was never read.
	DeliveryPending   MessageDelivery = "pending"
	DeliveryDelivered MessageDelivery = "delivered"
	// DeliveryWithdrawn: it went back to whoever wrote it, before an agent read it.
	DeliveryWithdrawn MessageDelivery = "withdrawn"
)

// NeverRead: the turn ended before its agent had the message.
func (t TurnRecord) NeverRead() bool {
	return t.Delivery == DeliveryPending && (t.Status == TurnStatusFailed || t.Status == TurnStatusCancelled)
}
