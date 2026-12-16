/*
 * Copyright 2026 steadybit GmbH. All rights reserved.
 */

package common

import (
	"context"
	"errors"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/extension-azure/common/pollertest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testResponse struct{}

// scriptedOperation returns a FollowedOperation whose Begin hands out the given pollers: begun for a new
// request, resumed for a resume token. It records the resume tokens it was called with.
func scriptedOperation(begun, resumed *runtime.Poller[testResponse], beginErr error, tokens *[]string) FollowedOperation {
	return FollowedOperation{
		Begin: func(_ context.Context, resumeToken string) (Operation, error) {
			*tokens = append(*tokens, resumeToken)
			if resumeToken == "" {
				return ToOperation(begun, beginErr)
			}
			return ToOperation(resumed, nil)
		},
		Name:        `restart of virtual machine "vm-1"`,
		Completed:   `Virtual machine "vm-1" restarted.`,
		FailedTitle: `Failed to restart virtual machine "vm-1"`,
	}
}

func messageTexts(messages *action_kit_api.Messages) []string {
	if messages == nil {
		return nil
	}
	texts := make([]string, 0, len(*messages))
	for _, m := range *messages {
		texts = append(texts, string(*m.Level)+": "+m.Message)
	}
	return texts
}

func TestToOperation(t *testing.T) {
	_, err := ToOperation[testResponse](nil, errors.New("boom"))
	assert.EqualError(t, err, "boom")

	_, err = ToOperation[testResponse](nil, nil)
	assert.Error(t, err)

	op, err := ToOperation(pollertest.Done[testResponse](""), nil)
	require.NoError(t, err)
	assert.True(t, op.Done())
}

func TestStartOperation_running_storesResumeToken(t *testing.T) {
	var tokens []string
	state := OperationState{}
	result, err := StartOperation(context.Background(), &state, scriptedOperation(pollertest.Running[testResponse](2, ""), nil, nil, &tokens))

	require.NoError(t, err)
	assert.Equal(t, []string{""}, tokens)
	assert.NotEmpty(t, state.ResumeToken)
	assert.False(t, state.OperationDone)
	assert.Equal(t, []string{`info: Restart of virtual machine "vm-1" requested; waiting for Azure to complete it.`}, messageTexts(result.Messages))
}

func TestStartOperation_hintIsAdded(t *testing.T) {
	var tokens []string
	operation := scriptedOperation(pollertest.Running[testResponse](2, ""), nil, nil, &tokens)
	operation.Hint = "This usually takes 5 to 15 minutes."
	result, err := StartOperation(context.Background(), &OperationState{}, operation)

	require.NoError(t, err)
	assert.Equal(t, []string{`info: Restart of virtual machine "vm-1" requested; waiting for Azure to complete it. This usually takes 5 to 15 minutes.`}, messageTexts(result.Messages))
}

func TestStartOperation_doneRightAway(t *testing.T) {
	var tokens []string
	state := OperationState{}
	result, err := StartOperation(context.Background(), &state, scriptedOperation(pollertest.Done[testResponse](""), nil, nil, &tokens))

	require.NoError(t, err)
	assert.True(t, state.OperationDone)
	assert.Empty(t, state.ResumeToken)
	assert.Equal(t, []string{`info: Virtual machine "vm-1" restarted.`}, messageTexts(result.Messages))
}

func TestStartOperation_failedRightAway(t *testing.T) {
	var tokens []string
	state := OperationState{}
	_, err := StartOperation(context.Background(), &state, scriptedOperation(pollertest.Done[testResponse]("conflict"), nil, nil, &tokens))

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to restart virtual machine "vm-1"`)
	assert.Contains(t, err.Error(), "conflict")
	assert.True(t, state.OperationDone)
}

func TestStartOperation_rejected(t *testing.T) {
	var tokens []string
	state := OperationState{}
	_, err := StartOperation(context.Background(), &state, scriptedOperation(nil, nil, errors.New("forbidden"), &tokens))

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to restart virtual machine "vm-1"`)
	assert.Contains(t, err.Error(), "forbidden")
	assert.False(t, state.OperationDone)
	assert.Empty(t, state.ResumeToken)
}

func TestOperationStatus_running(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1"}
	result, err := OperationStatus(context.Background(), &state, scriptedOperation(nil, pollertest.Running[testResponse](2, ""), nil, &tokens))

	require.NoError(t, err)
	assert.False(t, result.Completed)
	assert.Nil(t, result.Messages)
	assert.Equal(t, []string{"token-1"}, tokens)
	assert.Equal(t, "token-1", state.ResumeToken)
	assert.False(t, state.OperationDone)
}

func TestOperationStatus_doneOk(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1"}
	result, err := OperationStatus(context.Background(), &state, scriptedOperation(nil, pollertest.Running[testResponse](1, ""), nil, &tokens))

	require.NoError(t, err)
	assert.True(t, result.Completed)
	assert.Equal(t, []string{`info: Virtual machine "vm-1" restarted.`}, messageTexts(result.Messages))
	assert.True(t, state.OperationDone)
	assert.Empty(t, state.ResumeToken)
}

func TestOperationStatus_doneFailed(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1"}
	_, err := OperationStatus(context.Background(), &state, scriptedOperation(nil, pollertest.Running[testResponse](1, "OperationNotAllowed"), nil, &tokens))

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to restart virtual machine "vm-1"`)
	assert.Contains(t, err.Error(), "OperationNotAllowed")
	assert.True(t, state.OperationDone)
}

func TestOperationStatus_readErrorsAreToleratedTwice(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1"}
	operation := scriptedOperation(nil, pollertest.Unreadable[testResponse]("timeout"), nil, &tokens)

	for i := 1; i < MaxConsecutiveReadErrors; i++ {
		result, err := OperationStatus(context.Background(), &state, operation)
		require.NoError(t, err)
		assert.False(t, result.Completed)
		assert.Nil(t, result.Messages)
		assert.Equal(t, i, state.ReadErrors)
	}

	_, err := OperationStatus(context.Background(), &state, operation)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to read the state of the restart of virtual machine "vm-1"`)
	assert.Contains(t, err.Error(), "timeout")
	assert.False(t, state.OperationDone)
	assert.Equal(t, "token-1", state.ResumeToken)
}

func TestOperationStatus_successfulReadResetsReadErrors(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1", ReadErrors: MaxConsecutiveReadErrors - 1}
	result, err := OperationStatus(context.Background(), &state, scriptedOperation(nil, pollertest.Running[testResponse](2, ""), nil, &tokens))

	require.NoError(t, err)
	assert.False(t, result.Completed)
	assert.Equal(t, 0, state.ReadErrors)
}

func TestOperationStatus_failureIsNotTolerated(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1"}
	_, err := OperationStatus(context.Background(), &state, scriptedOperation(nil, pollertest.Running[testResponse](1, "Conflict"), nil, &tokens))

	require.Error(t, err)
	assert.Equal(t, 0, state.ReadErrors)
}

func TestStopOperation_readErrorIsTreatedAsStillRunning(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1"}
	result, err := StopOperation(context.Background(), &state, scriptedOperation(nil, pollertest.Unreadable[testResponse]("timeout"), nil, &tokens))

	require.NoError(t, err)
	assert.Equal(t, []string{`warn: Restart of virtual machine "vm-1" is still running in Azure and can't be cancelled.`}, messageTexts(result.Messages))
	assert.Equal(t, 1, state.ReadErrors)
}

func TestStopOperation_thirdReadErrorIsReported(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1", ReadErrors: MaxConsecutiveReadErrors - 1}
	_, err := StopOperation(context.Background(), &state, scriptedOperation(nil, pollertest.Unreadable[testResponse]("timeout"), nil, &tokens))

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to read the state of the restart of virtual machine "vm-1"`)
}

func TestOperationStatus_alreadyDone(t *testing.T) {
	var tokens []string
	state := OperationState{OperationDone: true}
	result, err := OperationStatus(context.Background(), &state, scriptedOperation(nil, nil, nil, &tokens))

	require.NoError(t, err)
	assert.True(t, result.Completed)
	assert.Nil(t, result.Messages)
	assert.Empty(t, tokens)
}

func TestStopOperation_alreadyDone(t *testing.T) {
	var tokens []string
	result, err := StopOperation(context.Background(), &OperationState{OperationDone: true}, scriptedOperation(nil, nil, nil, &tokens))

	require.NoError(t, err)
	assert.Nil(t, result)
	assert.Empty(t, tokens)
}

func TestStopOperation_neverStarted(t *testing.T) {
	var tokens []string
	result, err := StopOperation(context.Background(), &OperationState{}, scriptedOperation(nil, nil, nil, &tokens))

	require.NoError(t, err)
	assert.Nil(t, result)
	assert.Empty(t, tokens)
}

func TestStopOperation_stillRunning(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1"}
	result, err := StopOperation(context.Background(), &state, scriptedOperation(nil, pollertest.Running[testResponse](2, ""), nil, &tokens))

	require.NoError(t, err)
	assert.Equal(t, []string{`warn: Restart of virtual machine "vm-1" is still running in Azure and can't be cancelled.`}, messageTexts(result.Messages))
	assert.Equal(t, []string{"token-1"}, tokens)
}

func TestStopOperation_doneMeanwhile(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1"}
	result, err := StopOperation(context.Background(), &state, scriptedOperation(nil, pollertest.Running[testResponse](1, ""), nil, &tokens))

	require.NoError(t, err)
	assert.Equal(t, []string{`info: Virtual machine "vm-1" restarted.`}, messageTexts(result.Messages))
	assert.True(t, state.OperationDone)
}

func TestStopOperation_failedMeanwhile(t *testing.T) {
	var tokens []string
	state := OperationState{ResumeToken: "token-1"}
	_, err := StopOperation(context.Background(), &state, scriptedOperation(nil, pollertest.Running[testResponse](1, "OperationNotAllowed"), nil, &tokens))

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to restart virtual machine "vm-1"`)
}

func TestPollerResumeTokenRoundTrip(t *testing.T) {
	// a running poller hands out a resume token; a done one doesn't
	running := pollertest.Running[testResponse](1, "")
	token, err := running.ResumeToken()
	require.NoError(t, err)
	assert.NotEmpty(t, token)

	_, err = pollertest.Done[testResponse]("").ResumeToken()
	assert.Error(t, err)
}
