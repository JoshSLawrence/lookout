package httpapi

// Hold takes every slot of l, as downloads streaming would, until the
// returned func gives them back.
func (l *AuditExportLimiter) Hold() (release func()) {
	for range cap(l.slots) {
		l.slots <- struct{}{}
	}
	return func() {
		for range cap(l.slots) {
			<-l.slots
		}
	}
}

// ListQueryOf is listQueryOf, for TestListQueryCoversTheListsParameters.
var ListQueryOf = listQueryOf

// PresenceRequiredOrNull and PresenceRequiredIfSent are
// presenceRequiredOrNull and presenceRequiredIfSent, for
// TestPresenceListsMatchTheSpec.
var (
	PresenceRequiredOrNull = presenceRequiredOrNull
	PresenceRequiredIfSent = presenceRequiredIfSent
)
