/*
 * Copyright 2026 steadybit GmbH. All rights reserved.
 */

package common

import (
	"context"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
)

// AcceptedOperation tells what Azure answered to the request of a one-shot attack, which doesn't wait for the
// operation. It takes the result of a Begin* call and returns a sentence for the message of the step, or the error if
// Azure rejected the request or the operation has already failed.
func AcceptedOperation[T any](ctx context.Context, poller *runtime.Poller[T], err error) (string, error) {
	if err != nil {
		return "", err
	}
	if poller == nil {
		return "Azure accepted the request.", nil
	}
	if !poller.Done() {
		return "Azure accepted the request and is still working on it.", nil
	}
	if _, err := poller.Result(ctx); err != nil {
		return "", err
	}
	return "Azure has already completed it.", nil
}
