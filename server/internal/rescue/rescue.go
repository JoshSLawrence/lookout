// Package rescue holds what a job's timeout allows for besides what the job
// does, so that River doesn't rescue a job that's still running
// (worker.RescueStuckJobsAfter).
//
// River rescues a job once it has been running for longer than both
// RescueStuckJobsAfter and its own timeout, as it can't tell one whose worker
// died from one that's still at work. So the timeout of a job that may run
// for longer than RescueStuckJobsAfter is its own deadline, plus the longest
// the steps that run after that deadline on contexts of their own may take,
// such as recording what came of it, plus Margin.
package rescue

import "time"

// Margin is how much longer than everything it does a job's timeout lasts:
// for the time between River marking it running, by the database's clock, and
// starting it, for the worker's clock to differ from the database's, and for
// River to record that it ended.
const Margin = time.Minute
