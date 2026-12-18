//go:build linux

package executor

import (
	"context"

	"github.com/web-casa/divemakeup/internal/broker"
	"github.com/web-casa/divemakeup/internal/domain"
)

// linuxExecutor is the Slice 1A factory. It cannot submit XTest or any other input.
type linuxExecutor struct {
	opts Options
}

func newNativeExecutor(opts Options) broker.Executor {
	return &linuxExecutor{opts: opts}
}

func (e *linuxExecutor) Execute(context.Context, domain.Action) (domain.Outcome, error) {
	return domain.OutcomeRejected, ErrExecutionDisabled
}

func (e *linuxExecutor) ReleaseKey(string) error { return ErrExecutionDisabled }

func (e *linuxExecutor) ReleaseButton(string) error { return ErrExecutionDisabled }
