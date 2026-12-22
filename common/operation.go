/*
 * Copyright 2026 steadybit GmbH. All rights reserved.
 */

package common

import (
	"context"
	"errors"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/rs/zerolog/log"
)

// Operation is a long-running Azure operation (the poller returned by a Begin* method), whatever its result type.
type Operation interface {
	// Done reports whether the operation reached a terminal state.
	Done() bool
	// Poll reads the current state of the operation once.
	Poll(ctx context.Context) error
	// Result returns the outcome of a done operation: nil if it succeeded, the error Azure reports otherwise.
	Result(ctx context.Context) error
	// ResumeToken returns a token that resumes the poller of a running operation.
	ResumeToken() (string, error)
}

type pollerOperation[T any] struct {
	poller *runtime.Poller[T]
}

func (o pollerOperation[T]) Done() bool {
	return o.poller.Done()
}

func (o pollerOperation[T]) Poll(ctx context.Context) error {
	_, err := o.poller.Poll(ctx)
	return err
}

func (o pollerOperation[T]) Result(ctx context.Context) error {
	_, err := o.poller.Result(ctx)
	return err
}

func (o pollerOperation[T]) ResumeToken() (string, error) {
	return o.poller.ResumeToken()
}

// ToOperation wraps the result of a Begin* call, so it can be passed directly: common.ToOperation(client.BeginX(...)).
func ToOperation[T any](poller *runtime.Poller[T], err error) (Operation, error) {
	if err != nil {
		return nil, err
	}
	if poller == nil {
		return nil, errors.New("azure returned no poller for the operation")
	}
	return pollerOperation[T]{poller: poller}, nil
}

// PollOnce polls a running operation once. done reports whether the operation completed; err is then its
// outcome. For an operation that is not done, err means its state could not be read.
func PollOnce(ctx context.Context, op Operation) (done bool, err error) {
	if !op.Done() {
		if err := op.Poll(ctx); err != nil {
			return false, err
		}
		if !op.Done() {
			return false, nil
		}
	}
	return true, op.Result(ctx)
}

// MaxConsecutiveReadErrors is the number of failed reads of an operation's state in a row at which the step
// reports an error. Fewer failed reads are taken as transient: the operation is treated as still running.
const MaxConsecutiveReadErrors = 3

// TolerateReadError counts a failed read of the state of an operation, described by name. Below
// MaxConsecutiveReadErrors failed reads in a row, it logs a warning and returns true: the caller treats the
// operation as still running. At the limit it returns false: the caller reports the error.
func TolerateReadError(readErrors *int, name string, err error) bool {
	*readErrors++
	if *readErrors >= MaxConsecutiveReadErrors {
		return false
	}
	log.Warn().Err(err).Msgf("Failed to read the state of the %s (%d of %d failed reads in a row); trying again.", name, *readErrors, MaxConsecutiveReadErrors)
	return true
}
