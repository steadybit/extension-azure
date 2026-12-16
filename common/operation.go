/*
 * Copyright 2026 steadybit GmbH. All rights reserved.
 */

package common

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/rs/zerolog/log"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	extension_kit "github.com/steadybit/extension-kit"
	"github.com/steadybit/extension-kit/extutil"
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

// OperationState is the part of an action state that follows a long-running Azure operation from Start to
// Status and Stop. It is embedded in the action states and travels through the agent as JSON.
type OperationState struct {
	// ResumeToken resumes the poller of the running operation. Empty when there is no running operation.
	ResumeToken string
	// OperationDone is set once the outcome of the operation was reported.
	OperationDone bool
	// ReadErrors counts the reads of the operation's state that failed in a row.
	ReadErrors int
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

// FollowedOperation describes an operation of a one-shot attack: how to begin or resume it, and how to talk about it.
type FollowedOperation struct {
	// Begin calls the Begin* method of the operation. With an empty resume token it requests the operation from
	// Azure; with a resume token it resumes the poller of the running operation without sending a new request.
	Begin func(ctx context.Context, resumeToken string) (Operation, error)
	// Name is the operation as a noun phrase, e.g. `restart of virtual machine "my-vm"`.
	Name string
	// Completed is the message reported once the operation succeeded, e.g. `Virtual machine "my-vm" restarted.`.
	Completed string
	// FailedTitle is the error title used if Azure rejects or fails the operation, e.g. `Failed to restart virtual machine "my-vm"`.
	FailedTitle string
	// Hint is an optional sentence added to the message of Start while the operation runs, e.g. how long it usually takes.
	Hint string
}

// StartOperation requests the operation from Azure. An operation Azure completed right away is reported at
// once; a running one is recorded in the state, for OperationStatus to follow it.
func StartOperation(ctx context.Context, state *OperationState, operation FollowedOperation) (*action_kit_api.StartResult, error) {
	op, err := operation.Begin(ctx, "")
	if err != nil {
		return nil, extension_kit.ToError(operation.FailedTitle, err)
	}
	if op.Done() {
		state.OperationDone = true
		if err := op.Result(ctx); err != nil {
			return nil, extension_kit.ToError(operation.FailedTitle, err)
		}
		return &action_kit_api.StartResult{Messages: infoMessage(operation.Completed)}, nil
	}
	token, err := op.ResumeToken()
	if err != nil {
		return nil, extension_kit.ToError(fmt.Sprintf("Failed to follow the %s", operation.Name), err)
	}
	state.ResumeToken = token
	message := fmt.Sprintf("%s requested; waiting for Azure to complete it.", capitalize(operation.Name))
	if operation.Hint != "" {
		message += " " + operation.Hint
	}
	return &action_kit_api.StartResult{Messages: infoMessage(message)}, nil
}

// OperationStatus polls the running operation once. It completes the step when the operation is done: with a
// message if it succeeded, with an error if Azure reports one. A failed read of the operation's state only
// errors the step at the MaxConsecutiveReadErrors-th failure in a row.
func OperationStatus(ctx context.Context, state *OperationState, operation FollowedOperation) (*action_kit_api.StatusResult, error) {
	if state.OperationDone || state.ResumeToken == "" {
		return &action_kit_api.StatusResult{Completed: true}, nil
	}
	done, err := pollFollowedOperation(ctx, state, operation, true)
	if !done {
		if err != nil {
			return nil, err
		}
		return &action_kit_api.StatusResult{Completed: false}, nil
	}
	if err != nil {
		return nil, err
	}
	return &action_kit_api.StatusResult{Completed: true, Messages: infoMessage(operation.Completed)}, nil
}

// StopOperation undoes nothing: what the operation changed stays changed. If the step is stopped before the
// operation is done, it reports that the operation goes on in Azure; an operation that finished meanwhile is
// reported like in OperationStatus. A failed read of the operation's state is returned as an error, so the agent
// retries the stop: a stop has no next call that could read it again, and a failed operation would otherwise
// never be reported.
func StopOperation(ctx context.Context, state *OperationState, operation FollowedOperation) (*action_kit_api.StopResult, error) {
	if state.OperationDone || state.ResumeToken == "" {
		return nil, nil
	}
	done, err := pollFollowedOperation(ctx, state, operation, false)
	if !done {
		if err != nil {
			return nil, err
		}
		return &action_kit_api.StopResult{
			Messages: &action_kit_api.Messages{{
				Level:   extutil.Ptr(action_kit_api.Warn),
				Message: fmt.Sprintf("%s is still running in Azure and can't be cancelled.", capitalize(operation.Name)),
			}},
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return &action_kit_api.StopResult{Messages: infoMessage(operation.Completed)}, nil
}

// pollFollowedOperation resumes the operation from the state and polls it once. Errors are returned as extension
// errors. With tolerateReadErrors, a failed read below MaxConsecutiveReadErrors in a row is taken as still running.
func pollFollowedOperation(ctx context.Context, state *OperationState, operation FollowedOperation, tolerateReadErrors bool) (done bool, err error) {
	op, err := operation.Begin(ctx, state.ResumeToken)
	if err != nil {
		return false, extension_kit.ToError(fmt.Sprintf("Failed to resume following the %s", operation.Name), err)
	}
	done, err = PollOnce(ctx, op)
	if !done && err != nil {
		if tolerateReadErrors && TolerateReadError(&state.ReadErrors, operation.Name, err) {
			return false, nil
		}
		return false, extension_kit.ToError(fmt.Sprintf("Failed to read the state of the %s", operation.Name), err)
	}
	state.ReadErrors = 0
	if !done {
		return false, nil
	}
	state.OperationDone = true
	state.ResumeToken = ""
	if err != nil {
		return true, extension_kit.ToError(operation.FailedTitle, err)
	}
	return true, nil
}

func infoMessage(message string) *action_kit_api.Messages {
	return &action_kit_api.Messages{{
		Level:   extutil.Ptr(action_kit_api.Info),
		Message: message,
	}}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
