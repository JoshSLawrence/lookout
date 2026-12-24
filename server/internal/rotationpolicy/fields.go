package rotationpolicy

import "slices"

// Field names one of the five values of a Schedule, as the API does.
type Field string

// The five values.
const (
	FieldLifetime              Field = "lifetimeDays"
	FieldHeadsUpOffset         Field = "headsUpOffsetDays"
	FieldRotationThreshold     Field = "rotationThresholdDays"
	FieldDeletionWarningOffset Field = "deletionWarningOffsetDays"
	FieldGracePeriod           Field = "gracePeriodDays"
)

// Fields are the five, in the rotation schedule's order.
var Fields = []Field{FieldLifetime, FieldHeadsUpOffset, FieldRotationThreshold, FieldDeletionWarningOffset, FieldGracePeriod}

// Valid reports whether f is one of the five.
func (f Field) Valid() bool { return slices.Contains(Fields, f) }

// Name is what the app calls the value.
func (f Field) Name() string {
	switch f {
	case FieldLifetime:
		return "Lifetime"
	case FieldHeadsUpOffset:
		return "Heads-up email"
	case FieldRotationThreshold:
		return "Rotation"
	case FieldDeletionWarningOffset:
		return "Deletion warning email"
	case FieldGracePeriod:
		return "Grace period"
	}
	return string(f)
}

// value is where s keeps f, which must be Valid.
func (s *Schedule) value(f Field) *int {
	switch f {
	case FieldLifetime:
		return &s.LifetimeDays
	case FieldHeadsUpOffset:
		return &s.HeadsUpOffsetDays
	case FieldRotationThreshold:
		return &s.RotationThresholdDays
	case FieldDeletionWarningOffset:
		return &s.DeletionWarningOffsetDays
	default:
		return &s.GracePeriodDays
	}
}

// Days is s's value of f, which must be Valid.
func (s Schedule) Days(f Field) int { return *s.value(f) }

// With is s with its value of f, which must be Valid, set to days.
func (s Schedule) With(f Field, days int) Schedule {
	*s.value(f) = days
	return s
}
