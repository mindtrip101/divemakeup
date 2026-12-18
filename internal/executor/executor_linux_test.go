//go:build linux

package executor

import (
	"context"
	"errors"
	"testing"

	"github.com/web-casa/divemakeup/internal/domain"
)

func TestSlice1AInjectionCompiledOff(t *testing.T) {
	ex := New(Options{SourceTag: 1})
	out, err := ex.Execute(context.Background(), domain.Action{})
	if out != domain.OutcomeRejected || !errors.Is(err, ErrExecutionDisabled) {
		t.Fatalf("execute out=%v err=%v", out, err)
	}
	if err := ex.ReleaseKey("a"); !errors.Is(err, ErrExecutionDisabled) {
		t.Fatal(err)
	}
	if err := ex.ReleaseButton("left"); !errors.Is(err, ErrExecutionDisabled) {
		t.Fatal(err)
	}
	rel := NewReleaseOnly(7)
	if _, err := rel.Execute(context.Background(), domain.Action{}); !errors.Is(err, ErrReleaseOnly) {
		t.Fatal(err)
	}
	if err := rel.ReleaseKey("a"); !errors.Is(err, ErrExecutionDisabled) {
		t.Fatal(err)
	}
}
