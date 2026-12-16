/*
 * Copyright 2026 steadybit GmbH. All rights reserved.
 */

// Package pollertest builds azcore pollers with a scripted outcome, for tests of actions that follow
// long-running Azure operations. It does not talk to Azure.
package pollertest

import (
	"context"
	"errors"
	"net/http"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
)

// Handler is a runtime.PollingHandler whose outcome is scripted. Its fields are exported, so a poller built on
// it hands out resume tokens like a real one.
type Handler[T any] struct {
	// PollsUntilDone is the number of polls after which the operation is done; 0 means done right away.
	PollsUntilDone int
	// Polls counts the polls so far.
	Polls int
	// Error is the error Azure reports for the done operation; empty means it succeeded.
	Error string
	// PollError is returned by every poll; it simulates that the state of the operation can't be read.
	PollError string
}

func (h *Handler[T]) Done() bool {
	return h.Polls >= h.PollsUntilDone
}

func (h *Handler[T]) Poll(context.Context) (*http.Response, error) {
	if h.PollError != "" {
		return nil, errors.New(h.PollError)
	}
	h.Polls++
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}}, nil
}

func (h *Handler[T]) Result(context.Context, *T) error {
	if h.Error != "" {
		return errors.New(h.Error)
	}
	return nil
}

// New returns a poller driven by the given handler.
func New[T any](h *Handler[T]) *runtime.Poller[T] {
	p, err := runtime.NewPoller[T](nil, runtime.Pipeline{}, &runtime.NewPollerOptions[T]{Handler: h})
	if err != nil {
		panic(err)
	}
	return p
}

// Running returns a poller of an operation that is done after the given number of polls (at least 1), with
// errorMessage as its outcome (empty for success).
func Running[T any](pollsUntilDone int, errorMessage string) *runtime.Poller[T] {
	return New(&Handler[T]{PollsUntilDone: max(pollsUntilDone, 1), Error: errorMessage})
}

// Done returns a poller of an operation that is already done, with errorMessage as its outcome (empty for success).
func Done[T any](errorMessage string) *runtime.Poller[T] {
	return New(&Handler[T]{Error: errorMessage})
}

// Unreadable returns a poller of a running operation whose state can't be read.
func Unreadable[T any](errorMessage string) *runtime.Poller[T] {
	return New(&Handler[T]{PollsUntilDone: 1, PollError: errorMessage})
}
