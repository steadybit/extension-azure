/*
 * Copyright 2026 steadybit GmbH. All rights reserved.
 */

package common

import (
	"context"
	"errors"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/steadybit/extension-azure/common/pollertest"
	"github.com/stretchr/testify/assert"
)

func TestAcceptedOperation(t *testing.T) {
	tests := []struct {
		name    string
		poller  *runtime.Poller[testResponse]
		err     error
		want    string
		wantErr string
	}{
		{name: "rejected", err: errors.New("denied"), wantErr: "denied"},
		{name: "no poller", want: "Azure accepted the request."},
		{name: "running", poller: pollertest.Running[testResponse](1, ""), want: "Azure accepted the request and is still working on it."},
		{name: "completed", poller: pollertest.Done[testResponse](""), want: "Azure has already completed it."},
		{name: "failed", poller: pollertest.Done[testResponse]("no capacity"), wantErr: "no capacity"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := AcceptedOperation(context.Background(), tt.poller, tt.err)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
