package extvm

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

func TestAzureVirtualMachineStateAction_Prepare(t *testing.T) {
	action := virtualMachineStateAction{}

	tests := []struct {
		name        string
		requestBody action_kit_api.PrepareActionRequestBody
		wantedError error
		wantedState *VirtualMachineStateChangeState
	}{
		{
			name: "Should return config",
			requestBody: extutil.JsonMangle(action_kit_api.PrepareActionRequestBody{
				Config: map[string]any{
					"action": "power-off",
				},
				Target: new(action_kit_api.Target{
					Attributes: map[string][]string{
						"azure-vm.vm.name":          {"my-vm"},
						"azure.subscription.id":     {"42"},
						"azure.resource-group.name": {"rg0815"},
					},
				}),
			}),

			wantedState: &VirtualMachineStateChangeState{
				VmName:            "my-vm",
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
						"azure-vm.vm.name":          {"my-vm"},
						"azure.resource-group.name": {"rg0815"},
					},
				}),
			}),
			wantedError: extension_kit.ToError("Target is missing the \"azure.subscription.id\" attribute", nil),
		},
		{
			name: "Should return error if vm name is missing",
			requestBody: extutil.JsonMangle(action_kit_api.PrepareActionRequestBody{
				Config: map[string]any{
					"action": "power-off",
				},
				Target: new(action_kit_api.Target{
					Attributes: map[string][]string{
						"azure.subscription.id":     {"42"},
						"azure.resource-group.name": {"rg0815"},
					},
				}),
			}),
			wantedError: extension_kit.ToError("Target is missing the \"azure-vm.vm.name\" attribute", nil),
		},
		{
			name: "Should return error if resource-group is missing",
			requestBody: extutil.JsonMangle(action_kit_api.PrepareActionRequestBody{
				Config: map[string]any{
					"action": "power-off",
				},
				Target: new(action_kit_api.Target{
					Attributes: map[string][]string{
						"azure-vm.vm.name":      {"my-vm"},
						"azure.subscription.id": {"42"},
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
						"azure-vm.vm.name":          {"my-vm"},
						"azure.subscription.id":     {"42"},
						"azure.resource-group.name": {"rg0815"},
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
				assert.Equal(t, tt.wantedState.VmName, state.VmName)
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

func (m *azureClientApiMock) BeginRestart(ctx context.Context, resourceGroupName string, vmName string, options *armcompute.VirtualMachinesClientBeginRestartOptions) (*runtime.Poller[armcompute.VirtualMachinesClientRestartResponse], error) {
	args := m.Called(ctx, resourceGroupName, vmName, options.ResumeToken)
	return poller[armcompute.VirtualMachinesClientRestartResponse](args), args.Error(1)
}

func (m *azureClientApiMock) BeginDelete(ctx context.Context, resourceGroupName string, vmName string, options *armcompute.VirtualMachinesClientBeginDeleteOptions) (*runtime.Poller[armcompute.VirtualMachinesClientDeleteResponse], error) {
	args := m.Called(ctx, resourceGroupName, vmName, options.ResumeToken)
	return poller[armcompute.VirtualMachinesClientDeleteResponse](args), args.Error(1)
}

func (m *azureClientApiMock) BeginPowerOff(ctx context.Context, resourceGroupName string, vmName string, options *armcompute.VirtualMachinesClientBeginPowerOffOptions) (*runtime.Poller[armcompute.VirtualMachinesClientPowerOffResponse], error) {
	args := m.Called(ctx, resourceGroupName, vmName, options.ResumeToken)
	return poller[armcompute.VirtualMachinesClientPowerOffResponse](args), args.Error(1)
}

func (m *azureClientApiMock) BeginDeallocate(ctx context.Context, resourceGroupName string, vmName string, options *armcompute.VirtualMachinesClientBeginDeallocateOptions) (*runtime.Poller[armcompute.VirtualMachinesClientDeallocateResponse], error) {
	args := m.Called(ctx, resourceGroupName, vmName, options.ResumeToken)
	return poller[armcompute.VirtualMachinesClientDeallocateResponse](args), args.Error(1)
}

func newAction(api *azureClientApiMock) virtualMachineStateAction {
	return virtualMachineStateAction{clientProvider: func(account string) (virtualMachineStateChangeApi, error) {
		return api, nil
	}}
}

func newState(action string) *VirtualMachineStateChangeState {
	return &VirtualMachineStateChangeState{
		SubscriptionId:    "42",
		VmName:            "my-vm",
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

func TestAzureVirtualMachineStateAction_Describe(t *testing.T) {
	desc := (&virtualMachineStateAction{}).Describe()
	assert.Equal(t, action_kit_api.TimeControlInternal, desc.TimeControl)
	assert.NotNil(t, desc.Status)
}

func TestAzureVirtualMachineStateAction_StartRequestsEachOperation(t *testing.T) {
	tests := []struct {
		action, method, requested string
		running                   any
	}{
		{"restart", "BeginRestart", `Restart of virtual machine "my-vm" requested; waiting for Azure to complete it.`, pollertest.Running[armcompute.VirtualMachinesClientRestartResponse](1, "")},
		{"power-off", "BeginPowerOff", `Power-off of virtual machine "my-vm" requested; waiting for Azure to complete it.`, pollertest.Running[armcompute.VirtualMachinesClientPowerOffResponse](1, "")},
		{"delete", "BeginDelete", `Deletion of virtual machine "my-vm" requested; waiting for Azure to complete it.`, pollertest.Running[armcompute.VirtualMachinesClientDeleteResponse](1, "")},
		{"deallocate", "BeginDeallocate", `Deallocation of virtual machine "my-vm" requested; waiting for Azure to complete it.`, pollertest.Running[armcompute.VirtualMachinesClientDeallocateResponse](1, "")},
	}
	for _, tt := range tests {
		t.Run(tt.action, func(t *testing.T) {
			api := new(azureClientApiMock)
			api.On(tt.method, mock.Anything, "rg-42", "my-vm", "").Return(tt.running, nil)
			action := newAction(api)
			state := newState(tt.action)

			result, err := action.Start(context.Background(), state)

			require.NoError(t, err)
			assert.Equal(t, []string{"info: " + tt.requested}, messages(result.Messages))
			assert.NotEmpty(t, state.ResumeToken)
			assert.False(t, state.OperationDone)
			api.AssertExpectations(t)
		})
	}
}

func TestAzureVirtualMachineStateAction_StartDoneRightAway(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginPowerOff", mock.Anything, "rg-42", "my-vm", "").
		Return(pollertest.Done[armcompute.VirtualMachinesClientPowerOffResponse](""), nil)
	action := newAction(api)
	state := newState("power-off")

	result, err := action.Start(context.Background(), state)

	require.NoError(t, err)
	assert.Equal(t, []string{`info: Virtual machine "my-vm" powered off.`}, messages(result.Messages))
	assert.True(t, state.OperationDone)
}

func TestStartVirtualMachineStateChangeForwardsError(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginRestart", mock.Anything, "rg-42", "my-vm", "").Return(nil, errors.New("expected"))
	action := newAction(api)

	result, err := action.Start(context.Background(), newState("restart"))

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to restart virtual machine "my-vm"`)
	assert.Nil(t, result)
	api.AssertExpectations(t)
}

func TestStartVirtualMachineStateChangeRejectsUnknownAction(t *testing.T) {
	action := newAction(new(azureClientApiMock))
	_, err := action.Start(context.Background(), newState("explode"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Unknown state change attack "explode"`)
}

func TestAzureVirtualMachineStateAction_StatusRunning(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginDelete", mock.Anything, "rg-42", "my-vm", "token-1").
		Return(pollertest.Running[armcompute.VirtualMachinesClientDeleteResponse](2, ""), nil)
	action := newAction(api)
	state := newState("delete")
	state.ResumeToken = "token-1"

	result, err := action.Status(context.Background(), state)

	require.NoError(t, err)
	assert.False(t, result.Completed)
	assert.Nil(t, result.Messages)
	assert.Equal(t, "token-1", state.ResumeToken)
	api.AssertExpectations(t)
}

func TestAzureVirtualMachineStateAction_StatusDoneOk(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginDelete", mock.Anything, "rg-42", "my-vm", "token-1").
		Return(pollertest.Running[armcompute.VirtualMachinesClientDeleteResponse](1, ""), nil)
	action := newAction(api)
	state := newState("delete")
	state.ResumeToken = "token-1"

	result, err := action.Status(context.Background(), state)

	require.NoError(t, err)
	assert.True(t, result.Completed)
	assert.Equal(t, []string{`info: Virtual machine "my-vm" deleted.`}, messages(result.Messages))
	assert.True(t, state.OperationDone)
}

func TestAzureVirtualMachineStateAction_StatusDoneFailed(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginDeallocate", mock.Anything, "rg-42", "my-vm", "token-1").
		Return(pollertest.Running[armcompute.VirtualMachinesClientDeallocateResponse](1, "OperationNotAllowed"), nil)
	action := newAction(api)
	state := newState("deallocate")
	state.ResumeToken = "token-1"

	_, err := action.Status(context.Background(), state)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to deallocate virtual machine "my-vm"`)
	assert.Contains(t, err.Error(), "OperationNotAllowed")
	assert.True(t, state.OperationDone)
}

func TestAzureVirtualMachineStateAction_StopUndoesNothingWhenDone(t *testing.T) {
	api := new(azureClientApiMock)
	action := newAction(api)
	state := newState("power-off")
	state.OperationDone = true

	result, err := action.Stop(context.Background(), state)

	require.NoError(t, err)
	assert.Nil(t, result)
	api.AssertNotCalled(t, "BeginPowerOff", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestAzureVirtualMachineStateAction_StopWhileRunning(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginRestart", mock.Anything, "rg-42", "my-vm", "token-1").
		Return(pollertest.Running[armcompute.VirtualMachinesClientRestartResponse](2, ""), nil)
	action := newAction(api)
	state := newState("restart")
	state.ResumeToken = "token-1"

	result, err := action.Stop(context.Background(), state)

	require.NoError(t, err)
	assert.Equal(t, []string{`warn: Restart of virtual machine "my-vm" is still running in Azure and can't be cancelled.`}, messages(result.Messages))
	api.AssertExpectations(t)
}

func TestAzureVirtualMachineStateAction_StopAfterFailure(t *testing.T) {
	api := new(azureClientApiMock)
	api.On("BeginRestart", mock.Anything, "rg-42", "my-vm", "token-1").
		Return(pollertest.Running[armcompute.VirtualMachinesClientRestartResponse](1, "Conflict"), nil)
	action := newAction(api)
	state := newState("restart")
	state.ResumeToken = "token-1"

	_, err := action.Stop(context.Background(), state)

	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to restart virtual machine "my-vm"`)
}
