package executor

import (
	"context"
	"errors"
)

// Outcome is the single vocabulary for how a whole query run ended. It is
// deliberately not the same thing as a Go error: per-engine failures are
// reported here while the call itself returns successfully, and an empty match
// set is a success. REST, Skill, MCP and the async task manager all report this
// same value, so one run cannot look like "succeeded" on one transport and
// "failed" on another.
type Outcome string

const (
	// OutcomeSucceeded means every requested engine answered. Zero matches is
	// still success: the engines answered "nothing matched", which is a
	// different statement from "the query failed".
	OutcomeSucceeded Outcome = "succeeded"
	// OutcomePartial means at least one engine answered and at least one did
	// not: unknown engine, disabled engine, failed authentication, exhausted
	// quota or a search error. The assets that came back stay in the response.
	OutcomePartial Outcome = "partial"
	// OutcomeFailed means no requested engine answered, so nothing in the
	// response is evidence about the target.
	OutcomeFailed Outcome = "failed"
	// OutcomeCanceled means the caller canceled before the run could finish.
	// Whatever was already collected is kept, but it is not a full answer.
	OutcomeCanceled Outcome = "canceled"
	// OutcomeTimedOut means the run's deadline expired. Like cancellation this
	// describes the run, not the target: an engine that never got to answer is
	// not an engine that failed.
	OutcomeTimedOut Outcome = "timed_out"
)

// DeriveOutcome classifies a finished run from the per-engine evidence and the
// context it ran under. Cancellation and timeout win over the engine tally:
// when a run was cut short, "every engine failed" is an artefact of the
// interruption rather than a statement about the engines.
func DeriveOutcome(ctx context.Context, engineStats map[string]*EngineResultStats) Outcome {
	if ctx != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return OutcomeTimedOut
		case errors.Is(ctx.Err(), context.Canceled):
			return OutcomeCanceled
		}
	}
	if len(engineStats) == 0 {
		// No engine was even attempted: nothing answered, so nothing succeeded.
		return OutcomeFailed
	}
	answered, failed := 0, 0
	for _, stats := range engineStats {
		if stats == nil {
			continue
		}
		if stats.Error == "" {
			answered++
			continue
		}
		failed++
	}
	switch {
	case answered == 0:
		return OutcomeFailed
	case failed > 0:
		return OutcomePartial
	default:
		return OutcomeSucceeded
	}
}
