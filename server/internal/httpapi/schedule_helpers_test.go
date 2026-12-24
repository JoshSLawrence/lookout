package httpapi_test

import (
	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// builtinSchedule is the Rotation schedule of a new Rotation binding in an
// Organization that has changed no default.
func builtinSchedule() api.RotationSchedule {
	return api.RotationSchedule{
		LifetimeDays: 180, HeadsUpOffsetDays: 40, RotationThresholdDays: 30, DeletionWarningOffsetDays: 15, GracePeriodDays: 0,
	}
}

// days are some of a Rotation schedule's values, to change in one.
type days struct {
	Lifetime, HeadsUp, Rotation, DeletionWarning, GracePeriod *int
}

// in is s with d's values.
func (d days) in(s api.RotationSchedule) api.RotationSchedule {
	for to, from := range map[*int]*int{
		&s.LifetimeDays: d.Lifetime, &s.HeadsUpOffsetDays: d.HeadsUp, &s.RotationThresholdDays: d.Rotation,
		&s.DeletionWarningOffsetDays: d.DeletionWarning, &s.GracePeriodDays: d.GracePeriod,
	} {
		if from != nil {
			*to = *from
		}
	}
	return s
}

// startingSchedule is what the form opens with for a new Rotation binding
// of the app registration: the defaults of the Team that claims it, over the
// Organization's.
func (o *bindingsOrg) startingSchedule(app uuid.UUID) api.RotationSchedule {
	o.h.t.Helper()
	ctx, m := o.h.t.Context(), o.h.membership("contoso", o.avery)
	d, err := tenancy.New(o.h.pool, nil, nil).Defaults(ctx, m)
	if err != nil {
		o.h.t.Fatal(err)
	}
	team, err := tenancy.LoadTeamDefaults(ctx, dbqOf(o.h), m.OrgID, o.detail(app).AppRegistration.TeamId)
	if err != nil {
		o.h.t.Fatal(err)
	}
	s := rotationpolicy.ForTeam(d.Defaults, team).Schedule()
	return api.RotationSchedule{
		LifetimeDays: s.LifetimeDays, HeadsUpOffsetDays: s.HeadsUpOffsetDays, RotationThresholdDays: s.RotationThresholdDays,
		DeletionWarningOffsetDays: s.DeletionWarningOffsetDays, GracePeriodDays: s.GracePeriodDays,
	}
}
