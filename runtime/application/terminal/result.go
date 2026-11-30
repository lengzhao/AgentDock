package terminal

import (
	"errors"
	"fmt"
	"github.com/lengzhao/pluginkit/build"
	"io"
)

type Error struct {
	Cause error
	Code  int
}

func (e *Error) Error() string          { return e.Cause.Error() }
func (e *Error) Unwrap() error          { return e.Cause }
func (e *Error) CancellationOnly() bool { return false }
func (e *Error) ExitCode() int          { return e.Code }
func Command(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := err.(*Error); ok {
		return err
	}
	code := 1
	// Framework failures, including cleanup, cannot inherit a nested success code.
	if _, framework := err.(*build.OperationError); !framework {
		var coded interface{ ExitCode() int }
		if errors.As(err, &coded) {
			code = coded.ExitCode()
		}
	}
	return &Error{Cause: err, Code: code}
}
func Project(err error, id, kind string) error {
	op, ok := err.(*build.OperationError)
	if !ok || op == nil || len(op.CleanupErrors()) != 0 {
		return err
	}
	detail, ok := op.PrimaryError().(*build.Error)
	if !ok || detail == nil || detail.Stage != build.StageUse || detail.ID != id || detail.Use != kind {
		return err
	}
	if own, ok := detail.Err.(*Error); ok {
		return own
	}
	return err
}
func Report(err error, w io.Writer) int {
	if err == nil {
		return 0
	}
	fmt.Fprintln(w, "agentdock:", err)
	if own, ok := err.(*Error); ok {
		return own.Code
	}
	return 1
}
