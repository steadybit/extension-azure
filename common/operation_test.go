/*
 * Copyright 2026 steadybit GmbH. All rights reserved.
 */

package common

import (
	"context"
	"errors"
	"testing"

	"github.com/steadybit/extension-azure/common/pollertest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testResponse struct{}

func TestToOperation(t *testing.T) {
	_, err := ToOperation[testResponse](nil, errors.New("boom"))
	assert.EqualError(t, err, "boom")

	_, err = ToOperation[testResponse](nil, nil)
	assert.Error(t, err)

	op, err := ToOperation(pollertest.Done[testResponse](""), nil)
	require.NoError(t, err)
	assert.True(t, op.Done())
}

func TestPollOnce(t *testing.T) {
	op, err := ToOperation(pollertest.Running[testResponse](2, "boom"), nil)
	require.NoError(t, err)

	done, err := PollOnce(context.Background(), op)
	assert.False(t, done)
	assert.NoError(t, err)

	done, err = PollOnce(context.Background(), op)
	assert.True(t, done)
	assert.EqualError(t, err, "boom")
}

func TestTolerateReadError(t *testing.T) {
	readErrors := 0
	assert.True(t, TolerateReadError(&readErrors, "restart", errors.New("unavailable")))
	assert.True(t, TolerateReadError(&readErrors, "restart", errors.New("unavailable")))
	assert.False(t, TolerateReadError(&readErrors, "restart", errors.New("unavailable")))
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
