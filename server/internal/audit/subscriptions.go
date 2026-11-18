package audit

// Actions on Subscriptions. Each entry targets the Subscription, and its
// details name the event kinds and the rule. The actor is the Subscriber.
// Entries from before Teams stopped having Subscriptions also have
// details.subscriber, "account" or "team", with details.team and the
// related Team for a Team's.
const (
	SubscriptionCreated Action = "subscription.created"
	SubscriptionUpdated Action = "subscription.updated"
	SubscriptionDeleted Action = "subscription.deleted"
)

// TargetSubscription is a Subscription, identified by its ID.
const TargetSubscription = "subscription"
