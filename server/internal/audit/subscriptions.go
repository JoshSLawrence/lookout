package audit

// Actions on Subscriptions. Each entry targets the Subscription, and its
// details name the Subscriber (details.subscriber is "account" or "team",
// with details.team for a Team), the event kinds and the rule.
const (
	SubscriptionCreated Action = "subscription.created"
	SubscriptionUpdated Action = "subscription.updated"
	SubscriptionDeleted Action = "subscription.deleted"
)

// TargetSubscription is a Subscription, identified by its ID.
const TargetSubscription = "subscription"
