/*
 * Copyright 2023 steadybit GmbH. All rights reserved.
 */

package extscalesetinstance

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

type scaleSetInstanceAction struct {
	clientProvider func(account string) (scaleSetInstanceChangeApi, error)
}

// Make sure scaleSetInstanceAction implements all required interfaces
var _ action_kit_sdk.ActionWithStatus[ScaleSetInstanceChangeState] = (*scaleSetInstanceAction)(nil)
var _ action_kit_sdk.ActionWithStop[ScaleSetInstanceChangeState] = (*scaleSetInstanceAction)(nil)

type ScaleSetInstanceChangeState struct {
	SubscriptionId    string
	VmScaleSetName    string
	InstanceID        string
	ResourceGroupName string
	Action            string
	// OperationState follows the state change in Azure until it is done.
	common.OperationState
}

type scaleSetInstanceChangeApi interface {
	BeginRestart(ctx context.Context, resourceGroupName string, vmScaleSetName string, instanceID string, options *armcompute.VirtualMachineScaleSetVMsClientBeginRestartOptions) (*runtime.Poller[armcompute.VirtualMachineScaleSetVMsClientRestartResponse], error)
	BeginDelete(ctx context.Context, resourceGroupName string, vmScaleSetName string, instanceID string, options *armcompute.VirtualMachineScaleSetVMsClientBeginDeleteOptions) (*runtime.Poller[armcompute.VirtualMachineScaleSetVMsClientDeleteResponse], error)
	BeginPowerOff(ctx context.Context, resourceGroupName string, vmScaleSetName string, instanceID string, options *armcompute.VirtualMachineScaleSetVMsClientBeginPowerOffOptions) (*runtime.Poller[armcompute.VirtualMachineScaleSetVMsClientPowerOffResponse], error)
	BeginDeallocate(ctx context.Context, resourceGroupName string, vmScaleSetName string, instanceID string, options *armcompute.VirtualMachineScaleSetVMsClientBeginDeallocateOptions) (*runtime.Poller[armcompute.VirtualMachineScaleSetVMsClientDeallocateResponse], error)
}

func NewScaleSetInstanceStateAction() action_kit_sdk.Action[ScaleSetInstanceChangeState] {
	return &scaleSetInstanceAction{defaultClientProvider}
}

func (e *scaleSetInstanceAction) NewEmptyState() ScaleSetInstanceChangeState {
	return ScaleSetInstanceChangeState{}
}

func (e *scaleSetInstanceAction) Describe() action_kit_api.ActionDescription {
	return action_kit_api.ActionDescription{
		Id:          ScaleSetInstanceStateActionId,
		Label:       "Change scale set instance state",
		Description: "Restart, start, stop, deallocate or delete Azure scale set instances.",
		Version:     extbuild.GetSemverVersionStringOrUnknown(),
		Icon:        new(targetIcon),
		TargetSelection: new(action_kit_api.TargetSelection{
			TargetType: TargetIDScaleSetInstance,
			SelectionTemplates: new([]action_kit_api.TargetSelectionTemplate{
				{
					Label:       "Cluster name",
					Description: new("Find Azure scale set instance by cluster name"),
					Query:       "azure-containerservice-managed-cluster.name=\"\"",
				},
				{
					Label:       "Instance name",
					Description: new("Find Azure scale set instance by name"),
					Query:       "azure-scale-set-instance.name=\"\"",
				},
				{
					Label:       "Scale set name",
					Description: new("Find Azure scale set instance by scale set name"),
					Query:       "azure-scale-set.name=\"\"",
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
				Description: new("The kind of state change operation to execute for the Azure scale set instances."),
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

func (e *scaleSetInstanceAction) Prepare(_ context.Context, state *ScaleSetInstanceChangeState, request action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	vmScaleSetName := request.Target.Attributes["azure-scale-set.name"]
	if len(vmScaleSetName) == 0 {
		return nil, extension_kit.ToError("Target is missing the \"azure-scaleset.name\" attribute", nil)
	}

	instanceId := request.Target.Attributes["azure-scale-set-instance.id"]
	if len(instanceId) == 0 {
		return nil, extension_kit.ToError("Target is missing the \"azure-scaleset-instance.id\" attribute", nil)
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
	state.VmScaleSetName = vmScaleSetName[0]
	state.InstanceID = instanceId[0]
	state.ResourceGroupName = resourceGroupName[0]
	state.Action = action.(string)
	return nil, nil
}

// Start requests the state change from Azure. Status follows it until Azure has completed it.
func (e *scaleSetInstanceAction) Start(ctx context.Context, state *ScaleSetInstanceChangeState) (*action_kit_api.StartResult, error) {
	operation, err := e.operation(state)
	if err != nil {
		return nil, err
	}
	return common.StartOperation(ctx, &state.OperationState, operation)
}

func (e *scaleSetInstanceAction) Status(ctx context.Context, state *ScaleSetInstanceChangeState) (*action_kit_api.StatusResult, error) {
	operation, err := e.operation(state)
	if err != nil {
		return nil, err
	}
	return common.OperationStatus(ctx, &state.OperationState, operation)
}

// Stop undoes nothing: a powered-off instance stays off, a deleted one stays deleted.
func (e *scaleSetInstanceAction) Stop(ctx context.Context, state *ScaleSetInstanceChangeState) (*action_kit_api.StopResult, error) {
	if state.OperationDone || state.ResumeToken == "" {
		return nil, nil
	}
	operation, err := e.operation(state)
	if err != nil {
		return nil, err
	}
	return common.StopOperation(ctx, &state.OperationState, operation)
}

type instanceOperationTexts struct {
	noun, verb, past string
}

var instanceOperations = map[string]instanceOperationTexts{
	"restart":    {noun: "restart", verb: "restart", past: "restarted"},
	"power-off":  {noun: "power-off", verb: "power off", past: "powered off"},
	"delete":     {noun: "deletion", verb: "delete", past: "deleted"},
	"deallocate": {noun: "deallocation", verb: "deallocate", past: "deallocated"},
}

// operation describes the state change of the action: how to begin or resume it, and how to talk about it.
func (e *scaleSetInstanceAction) operation(state *ScaleSetInstanceChangeState) (common.FollowedOperation, error) {
	texts, ok := instanceOperations[state.Action]
	if !ok {
		return common.FollowedOperation{}, extension_kit.ToError(fmt.Sprintf("Unknown state change attack \"%s\"", state.Action), nil)
	}
	client, err := e.clientProvider(state.SubscriptionId)
	if err != nil {
		return common.FollowedOperation{}, extension_kit.ToError(fmt.Sprintf("Failed to initialize Azure client for subscription %s", state.SubscriptionId), err)
	}
	rg, scaleSet, instance := state.ResourceGroupName, state.VmScaleSetName, state.InstanceID
	return common.FollowedOperation{
		Begin: func(ctx context.Context, resumeToken string) (common.Operation, error) {
			switch state.Action {
			case "restart":
				return common.ToOperation(client.BeginRestart(ctx, rg, scaleSet, instance, &armcompute.VirtualMachineScaleSetVMsClientBeginRestartOptions{ResumeToken: resumeToken}))
			case "power-off":
				return common.ToOperation(client.BeginPowerOff(ctx, rg, scaleSet, instance, &armcompute.VirtualMachineScaleSetVMsClientBeginPowerOffOptions{ResumeToken: resumeToken}))
			case "delete":
				return common.ToOperation(client.BeginDelete(ctx, rg, scaleSet, instance, &armcompute.VirtualMachineScaleSetVMsClientBeginDeleteOptions{ResumeToken: resumeToken}))
			default:
				return common.ToOperation(client.BeginDeallocate(ctx, rg, scaleSet, instance, &armcompute.VirtualMachineScaleSetVMsClientBeginDeallocateOptions{ResumeToken: resumeToken}))
			}
		},
		Name:        fmt.Sprintf("%s of instance \"%s\" of scale set \"%s\"", texts.noun, instance, scaleSet),
		Completed:   fmt.Sprintf("Instance \"%s\" of scale set \"%s\" %s.", instance, scaleSet, texts.past),
		FailedTitle: fmt.Sprintf("Failed to %s instance \"%s\" of scale set \"%s\"", texts.verb, instance, scaleSet),
	}, nil
}

func defaultClientProvider(subscriptionId string) (scaleSetInstanceChangeApi, error) {
	return common.GetVirtualMachineScaleSetVMsClient(subscriptionId)
}
