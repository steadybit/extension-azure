/*
 * Copyright 2023 steadybit GmbH. All rights reserved.
 */

package extvm

import (
	"context"
	"fmt"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v4"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/action-kit/go/action_kit_sdk"
	"github.com/steadybit/extension-azure/common"
	extension_kit "github.com/steadybit/extension-kit"
	"github.com/steadybit/extension-kit/extbuild"
)

type virtualMachineStateAction struct {
	clientProvider func(account string) (virtualMachineStateChangeApi, error)
}

// Make sure virtualMachineStateAction implements all required interfaces
var _ action_kit_sdk.ActionWithStatus[VirtualMachineStateChangeState] = (*virtualMachineStateAction)(nil)
var _ action_kit_sdk.ActionWithStop[VirtualMachineStateChangeState] = (*virtualMachineStateAction)(nil)

type VirtualMachineStateChangeState struct {
	SubscriptionId    string
	VmName            string
	ResourceGroupName string
	Action            string
	// OperationState follows the state change in Azure until it is done.
	common.OperationState
}

type virtualMachineStateChangeApi interface {
	BeginRestart(ctx context.Context, resourceGroupName string, vmName string, options *armcompute.VirtualMachinesClientBeginRestartOptions) (*runtime.Poller[armcompute.VirtualMachinesClientRestartResponse], error)
	BeginDelete(ctx context.Context, resourceGroupName string, vmName string, options *armcompute.VirtualMachinesClientBeginDeleteOptions) (*runtime.Poller[armcompute.VirtualMachinesClientDeleteResponse], error)
	BeginPowerOff(ctx context.Context, resourceGroupName string, vmName string, options *armcompute.VirtualMachinesClientBeginPowerOffOptions) (*runtime.Poller[armcompute.VirtualMachinesClientPowerOffResponse], error)
	BeginDeallocate(ctx context.Context, resourceGroupName string, vmName string, options *armcompute.VirtualMachinesClientBeginDeallocateOptions) (*runtime.Poller[armcompute.VirtualMachinesClientDeallocateResponse], error)
}

func NewVirtualMachineStateAction() action_kit_sdk.Action[VirtualMachineStateChangeState] {
	return &virtualMachineStateAction{defaultClientProvider}
}

func (e *virtualMachineStateAction) NewEmptyState() VirtualMachineStateChangeState {
	return VirtualMachineStateChangeState{}
}

func (e *virtualMachineStateAction) Describe() action_kit_api.ActionDescription {
	return action_kit_api.ActionDescription{
		Id:          VirtualMachineStateActionId,
		Label:       "Change virtual machine state",
		Description: "Restart, stop, deallocate or delete Azure virtual machines.",
		Version:     extbuild.GetSemverVersionStringOrUnknown(),
		Icon:        new(targetIcon),
		TargetSelection: new(action_kit_api.TargetSelection{
			TargetType: TargetIDVM,
			SelectionTemplates: new([]action_kit_api.TargetSelectionTemplate{
				{
					Label:       "VM name",
					Description: new("Find Azure virtual machine by name"),
					Query:       "azure-vm.vm.name=\"\"",
				},
				{
					Label:       "VM ID",
					Description: new("Find Azure virtual machine by VM ID"),
					Query:       "azure-vm.vm.id=\"\"",
				},
			}),
		}),
		Technology:  new("Azure"),
		Category:    new("Virtual Machines"),
		TimeControl: action_kit_api.TimeControlInternal,
		Kind:        action_kit_api.Attack,
		Parameters: []action_kit_api.ActionParameter{
			{
				Name:        "action",
				Label:       "Action",
				Description: new("The kind of state change operation to execute for the Azure virtual machines."),
				Required:    new(true),
				Type:        action_kit_api.ActionParameterTypeString,
				Options: new([]action_kit_api.ParameterOption{
					action_kit_api.ExplicitParameterOption{
						Label: "Restart",
						Value: "restart",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Power off",
						Value: "power-off",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Delete",
						Value: "delete",
					},
					action_kit_api.ExplicitParameterOption{
						Label: "Deallocate",
						Value: "deallocate",
					},
				}),
			},
		},
		Status: &action_kit_api.MutatingEndpointReferenceWithCallInterval{
			CallInterval: new("5s"),
		},
	}
}

func (e *virtualMachineStateAction) Prepare(_ context.Context, state *VirtualMachineStateChangeState, request action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	vmName := request.Target.Attributes["azure-vm.vm.name"]
	if len(vmName) == 0 {
		return nil, extension_kit.ToError("Target is missing the \"azure-vm.vm.name\" attribute", nil)
	}

	subscriptionId := request.Target.Attributes["azure.subscription.id"]
	if len(subscriptionId) == 0 {
		return nil, extension_kit.ToError("Target is missing the \"azure.subscription.id\" attribute", nil)
	}

	resourceGroupName := request.Target.Attributes["azure.resource-group.name"]
	if len(resourceGroupName) == 0 {
		return nil, extension_kit.ToError("Target is missing the \"azure.resource-group.name\" attribute", nil)
	}

	action := request.Config["action"]
	if action == nil {
		return nil, extension_kit.ToError("Missing attack action parameter", nil)
	}

	state.SubscriptionId = subscriptionId[0]
	state.VmName = vmName[0]
	state.ResourceGroupName = resourceGroupName[0]
	state.Action = action.(string)
	return nil, nil
}

// Start requests the state change from Azure. Status follows it until Azure has completed it.
func (e *virtualMachineStateAction) Start(ctx context.Context, state *VirtualMachineStateChangeState) (*action_kit_api.StartResult, error) {
	operation, err := e.operation(state)
	if err != nil {
		return nil, err
	}
	return common.StartOperation(ctx, &state.OperationState, operation)
}

func (e *virtualMachineStateAction) Status(ctx context.Context, state *VirtualMachineStateChangeState) (*action_kit_api.StatusResult, error) {
	operation, err := e.operation(state)
	if err != nil {
		return nil, err
	}
	return common.OperationStatus(ctx, &state.OperationState, operation)
}

// Stop undoes nothing: a powered-off virtual machine stays off, a deleted one stays deleted.
func (e *virtualMachineStateAction) Stop(ctx context.Context, state *VirtualMachineStateChangeState) (*action_kit_api.StopResult, error) {
	if state.OperationDone || state.ResumeToken == "" {
		return nil, nil
	}
	operation, err := e.operation(state)
	if err != nil {
		return nil, err
	}
	return common.StopOperation(ctx, &state.OperationState, operation)
}

type vmOperationTexts struct {
	noun, verb, past string
}

var vmOperations = map[string]vmOperationTexts{
	"restart":    {noun: "restart", verb: "restart", past: "restarted"},
	"power-off":  {noun: "power-off", verb: "power off", past: "powered off"},
	"delete":     {noun: "deletion", verb: "delete", past: "deleted"},
	"deallocate": {noun: "deallocation", verb: "deallocate", past: "deallocated"},
}

// operation describes the state change of the action: how to begin or resume it, and how to talk about it.
func (e *virtualMachineStateAction) operation(state *VirtualMachineStateChangeState) (common.FollowedOperation, error) {
	texts, ok := vmOperations[state.Action]
	if !ok {
		return common.FollowedOperation{}, extension_kit.ToError(fmt.Sprintf("Unknown state change attack \"%s\"", state.Action), nil)
	}
	client, err := e.clientProvider(state.SubscriptionId)
	if err != nil {
		return common.FollowedOperation{}, extension_kit.ToError(fmt.Sprintf("Failed to initialize Azure client for subscription %s", state.SubscriptionId), err)
	}
	rg, vm := state.ResourceGroupName, state.VmName
	return common.FollowedOperation{
		Begin: func(ctx context.Context, resumeToken string) (common.Operation, error) {
			switch state.Action {
			case "restart":
				return common.ToOperation(client.BeginRestart(ctx, rg, vm, &armcompute.VirtualMachinesClientBeginRestartOptions{ResumeToken: resumeToken}))
			case "power-off":
				return common.ToOperation(client.BeginPowerOff(ctx, rg, vm, &armcompute.VirtualMachinesClientBeginPowerOffOptions{ResumeToken: resumeToken}))
			case "delete":
				return common.ToOperation(client.BeginDelete(ctx, rg, vm, &armcompute.VirtualMachinesClientBeginDeleteOptions{ResumeToken: resumeToken}))
			default:
				return common.ToOperation(client.BeginDeallocate(ctx, rg, vm, &armcompute.VirtualMachinesClientBeginDeallocateOptions{ResumeToken: resumeToken}))
			}
		},
		Name:        fmt.Sprintf("%s of virtual machine \"%s\"", texts.noun, vm),
		Completed:   fmt.Sprintf("Virtual machine \"%s\" %s.", vm, texts.past),
		FailedTitle: fmt.Sprintf("Failed to %s virtual machine \"%s\"", texts.verb, vm),
	}, nil
}

func defaultClientProvider(subscriptionId string) (virtualMachineStateChangeApi, error) {
	return common.GetVirtualMachinesClient(subscriptionId)
}
