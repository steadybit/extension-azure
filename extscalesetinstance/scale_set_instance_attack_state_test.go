package extscalesetinstance

import (
	"context"
	"errors"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v4"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/extension-azure/common/pollertest"
	extension_kit "github.com/steadybit/extension-kit"
	"github.com/steadybit/extension-kit/extutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestAzureScaleSetInstanceAction_Prepare(t *testing.T) {
	action := scaleSetInstanceAction{}

	tests := []struct {
		name        string
		requestBody action_kit_api.PrepareActionRequestBody
		wantedError error
		wantedState *ScaleSetInstanceChangeState
	}{
		{
			name: "Should return config",
			requestBody: extutil.JsonMangle(action_kit_api.PrepareActionRequestBody{
				Config: map[string]any{
					"action": "power-off",
				},
				Target: new(action_kit_api.Target{
					Attributes: map[string][]string{
						"azure-scale-set.name":        {"my-scaleSet"},
						"azure.subscription.id":       {"42"},
						"azure.resource-group.name":   {"rg0815"},
						"azure-scale-set-instance.id": {"InstanceID0815"},
					},
				}),
			}),

			wantedState: &ScaleSetInstanceChangeState{
				VmScaleSetName:    "my-scaleSet",
				Action:            "power-off",
				SubscriptionId:    "42",
				ResourceGroupName: "rg0815",
			},
		},
		{
			name: "Should return error if subscription is missing",
			requestBody: extutil.JsonMangle(action_kit_api.PrepareActionRequestBody{
				Config: map[string]any{
					"action": "power-off",
				},
				Target: new(action_kit_api.Target{
					Attributes: map[string][]string{
						"azure-scale-set.name":        {"my-scaleSet"},
						"azure-scale-set-instance.id": {"InstanceID0815"},
						"azure.resource-group.name":   {"rg0815"},
					},
				}),
			}),
			wantedError: extension_kit.ToError("Target is missing the \"azure.subscription.id\" attribute", nil),
		},
		{
			name: "Should return error if instanceId is missing",
			requestBody: extutil.JsonMangle(action_kit_api.PrepareActionRequestBody{
				Config: map[string]any{
					"action": "power-off",
				},
				Target: new(action_kit_api.Target{
					Attributes: map[string][]string{
						"azure-scale-set.name":      {"my-scaleSet"},
						"azure.resource-group.name": {"rg0815"},
						"azure.subscription.id":     {"42"},
					},
				}),
			}),
			wantedError: extension_kit.ToError("Target is missing the \"azure-scaleset-instance.id\" attribute", nil),
		},
		{
			name: "Should return error if vm name is missing",
			requestBody: extutil.JsonMangle(action_kit_api.PrepareActionRequestBody{
				Config: map[string]any{
					"action": "power-off",
				},
				Target: new(action_kit_api.Target{
					Attributes: map[string][]string{
						"azure.subscription.id":       {"42"},
						"azure-scale-set-instance.id": {"InstanceID0815"},
						"azure.resource-group.name":   {"rg0815"},
					},
				}),
			}),
			wantedError: extension_kit.ToError("Target is missing the \"azure-scaleset.name\" attribute", nil),
		},
		{
			name: "Should return error if resource-group is missing",
			requestBody: extutil.JsonMangle(action_kit_api.PrepareActionRequestBody{
				Config: map[string]any{
					"action": "power-off",
				},
				Target: new(action_kit_api.Target{
					Attributes: map[string][]string{
						"azure-scale-set.name":        {"my-scaleSet"},
						"azure-scale-set-instance.id": {"InstanceID0815"},
						"azure.subscription.id":       {"42"},
					},
				}),
			}),
			wantedError: extension_kit.ToError("Target is missing the \"azure.resource-group.name\" attribute", nil),
		},
		{
			name: "Should return error if action is missing",
			requestBody: extutil.JsonMangle(action_kit_api.PrepareActionRequestBody{
				Config: map[string]any{},
				Target: new(action_kit_api.Target{
					Attributes: map[string][]string{
						"azure-scale-set.name":        {"my-scaleSet"},
						"azure-scale-set-instance.id": {"InstanceID0815"},
						"azure.subscription.id":       {"42"},
						"azure.resource-group.name":   {"rg0815"},
					},
				}),
			}),
			wantedError: extension_kit.ToError("Missing attack action parameter", nil),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			//Given
			state := action.NewEmptyState()
			request := tt.requestBody
			//When
			_, err := action.Prepare(context.Background(), &state, request)

			//Then
			if tt.wantedError != nil {
				assert.EqualError(t, err, tt.wantedError.Error())
			}
			if tt.wantedState != nil {
				assert.NoError(t, err)
				assert.Equal(t, tt.wantedState.ResourceGroupName, state.ResourceGroupName)
				assert.Equal(t, tt.wantedState.VmScaleSetName, state.VmScaleSetName)
				assert.Equal(t, tt.wantedState.SubscriptionId, state.SubscriptionId)
				assert.EqualValues(t, tt.wantedState.Action, state.Action)
			}
		})
	}
}

type azureClientApiMock struct {
	mock.Mock
}

// poller returns the poller the test set up for a call, or nil.
func poller[T any](args mock.Arguments) *runtime.Poller[T] {
	if p, ok := args.Get(0).(*runtime.Poller[T]); ok {
		return p
	}
	return nil
}

func (m *azureClientApiMock) BeginRestart(ctx context.Context, resourceGroupName string, vmScaleSetName string, instanceID string, options *armcompute.VirtualMachineScaleSetVMsClientBeginRestartOptions) (*runtime.Poller[armcompute.VirtualMachineScaleSetVMsClientRestartResponse], error) {
	args := m.Called(ctx, resourceGroupName, vmScaleSetName, instanceID, options.ResumeToken)
	return poller[armcompute.VirtualMachineScaleSetVMsClientRestartResponse](args), args.Error(1)
}

func (m *azureClientApiMock) BeginDelete(ctx context.Context, resourceGroupName string, vmScaleSetName string, instanceID string, options *armcompute.VirtualMachineScaleSetVMsClientBeginDeleteOptions) (*runtime.Poller[armcompute.VirtualMachineScaleSetVMsClientDeleteResponse], error) {
	args := m.Called(ctx, resourceGroupName, vmScaleSetName, instanceID, options.ResumeToken)
	return poller[armcompute.VirtualMachineScaleSetVMsClientDeleteResponse](args), args.Error(1)
}

func (m *azureClientApiMock) BeginPowerOff(ctx context.Context, resourceGroupName string, vmScaleSetName string, instanceID string, options *armcompute.VirtualMachineScaleSetVMsClientBeginPowerOffOptions) (*runtime.Poller[armcompute.VirtualMachineScaleSetVMsClientPowerOffResponse], error) {
	args := m.Called(ctx, resourceGroupName, vmScaleSetName, instanceID, options.ResumeToken)
	return poller[armcompute.VirtualMachineScaleSetVMsClientPowerOffResponse](args), args.Error(1)
}

func (m *azureClientApiMock) BeginDeallocate(ctx context.Context, resourceGroupName string, vmScaleSetName string, instanceID string, options *armcompute.VirtualMachineScaleSetVMsClientBeginDeallocateOptions) (*runtime.Poller[armcompute.VirtualMachineScaleSetVMsClientDeallocateResponse], error) {
	args := m.Called(ctx, resourceGroupName, vmScaleSetName, instanceID, options.ResumeToken)
	return poller[armcompute.VirtualMachineScaleSetVMsClientDeallocateResponse](args), args.Error(1)
}

func newAction(api *azureClientApiMock) *scaleSetInstanceAction {
	return &scaleSetInstanceAction{clientProvider: func(account string) (scaleSetInstanceChangeApi, error) {
		return api, nil
	}}
}

func newState(action string) *ScaleSetInstanceChangeState {
	return &ScaleSetInstanceChangeState{
		SubscriptionId:    "42",
		VmScaleSetName:    "my-scale-set",
		InstanceID:        "3",
		ResourceGroupName: "rg-42",
		Action:            action,
	}
}

func messages(m *action_kit_api.Messages) []string {
	if m == nil {
		return nil
	}
	texts := make([]string, 0, len(*m))
	for _, msg := range *m {
		texts = append(texts, string(*msg.Level)+": "+msg.Message)
	}
	return texts
}

func TestAzureScaleSetInstanceAction_Describe(t *testing.T) {
	desc := (&scaleSetInstanceAction{}).Describe()
	assert.Equal(t, action_kit_api.TimeControlInternal, desc.TimeControl)
	assert.NotNil(t, desc.Status)
}

func TestAzureScaleSetInstanceAction_StartRequestsEachOperation(t *testing.T) {
	tests := []struct {
		action, method, requested string
		running                   any
	}{
		{"restart", "BeginRestart", `Restart of instance "3" of scale set "my-scale-set" requested; waiting for Azure to complete it.`, pollertest.Running[armcompute.VirtualMachineScaleSetVMsClientRestartResponse](1, "")},
		{"power-off", "BeginPowerOff", `Power-off of instance "3" of scale set "my-scale-set" requested; waiting for Azure to complete it.`, pollertest.Running[armcompute.VirtualMachineScaleSetVMsClientPowerOffResponse](1, "")},
		{"delete", "BeginDelete", `Deletion of instance "3" of scale set "my-scale-set" requested; waiting for Azure to complete it.`, pollertest.Running[armcompute.VirtualMachineScaleSetVMsClientDeleteResponse](1, "")},
		{"deallocate", "BeginDeallocate", `Deallocation of instance "3" of scale set "my-scale-set" requested; waiting for Azure to complete it.`, pollertest.Running[armcompute.VirtualMachineScaleSetVMsClientDeallocateResponse](1, "")},
	}
	for _, tt := range tests {
		t.Run(tt.action, func(t *testing.T) {
			api := new(azureClientApiMock)
			api.On(tt.method, mock.Anything, "rg-42", "my-scale-set", "3", "").Return(tt.running, nil)
			action := newAction(api)
			state := newState(tt.action)

			result, err := action.Start(context.Background(), state)

			require.NoError(t, err)
			assert.Equal(t, []string{"info: " + tt.requested}, messages(result.Messages))
			assert.NotEmpty(t, state.ResumeToken)
			api.AssertExpectations(t)
		})
	}
}

func TestStartScaleSetInstanceChangeForwardsError(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginRestart", mock.Anything, "rg-42", "my-scale-set", "3", "").Return(nil, errors.New("expected"))
	action := newAction(api)

	result, err := action.Start(context.Background(), newState("restart"))

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to restart instance "3" of scale set "my-scale-set"`)
	assert.Nil(t, result)
	api.AssertExpectations(t)
}

func TestAzureScaleSetInstanceAction_StatusRunning(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginPowerOff", mock.Anything, "rg-42", "my-scale-set", "3", "token-1").
		Return(pollertest.Running[armcompute.VirtualMachineScaleSetVMsClientPowerOffResponse](2, ""), nil)
	action := newAction(api)
	state := newState("power-off")
	state.ResumeToken = "token-1"

	result, err := action.Status(context.Background(), state)

	require.NoError(t, err)
	assert.False(t, result.Completed)
	assert.Nil(t, result.Messages)
	api.AssertExpectations(t)
}

func TestAzureScaleSetInstanceAction_StatusDoneOk(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginPowerOff", mock.Anything, "rg-42", "my-scale-set", "3", "token-1").
		Return(pollertest.Running[armcompute.VirtualMachineScaleSetVMsClientPowerOffResponse](1, ""), nil)
	action := newAction(api)
	state := newState("power-off")
	state.ResumeToken = "token-1"

	result, err := action.Status(context.Background(), state)

	require.NoError(t, err)
	assert.True(t, result.Completed)
	assert.Equal(t, []string{`info: Instance "3" of scale set "my-scale-set" powered off.`}, messages(result.Messages))
	assert.True(t, state.OperationDone)
}

func TestAzureScaleSetInstanceAction_StatusDoneFailed(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginDelete", mock.Anything, "rg-42", "my-scale-set", "3", "token-1").
		Return(pollertest.Running[armcompute.VirtualMachineScaleSetVMsClientDeleteResponse](1, "Conflict"), nil)
	action := newAction(api)
	state := newState("delete")
	state.ResumeToken = "token-1"

	_, err := action.Status(context.Background(), state)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to delete instance "3" of scale set "my-scale-set"`)
}

func TestAzureScaleSetInstanceAction_StopUndoesNothingWhenDone(t *testing.T) {
	api := new(azureClientApiMock)
	state := newState("delete")
	state.OperationDone = true

	result, err := newAction(api).Stop(context.Background(), state)

	require.NoError(t, err)
	assert.Nil(t, result)
	api.AssertNotCalled(t, "BeginDelete", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestAzureScaleSetInstanceAction_StopWhileRunning(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginDeallocate", mock.Anything, "rg-42", "my-scale-set", "3", "token-1").
		Return(pollertest.Running[armcompute.VirtualMachineScaleSetVMsClientDeallocateResponse](2, ""), nil)
	state := newState("deallocate")
	state.ResumeToken = "token-1"

	result, err := newAction(api).Stop(context.Background(), state)

	require.NoError(t, err)
	assert.Equal(t, []string{`warn: Deallocation of instance "3" of scale set "my-scale-set" is still running in Azure and can't be cancelled.`}, messages(result.Messages))
}

func TestAzureScaleSetInstanceAction_StopAfterFailure(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginDeallocate", mock.Anything, "rg-42", "my-scale-set", "3", "token-1").
		Return(pollertest.Running[armcompute.VirtualMachineScaleSetVMsClientDeallocateResponse](1, "Conflict"), nil)
	state := newState("deallocate")
	state.ResumeToken = "token-1"

	_, err := newAction(api).Stop(context.Background(), state)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to deallocate instance "3" of scale set "my-scale-set"`)
}
