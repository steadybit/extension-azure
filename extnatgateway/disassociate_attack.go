/*
 * Copyright 2025 steadybit GmbH. All rights reserved.
 */

package extnatgateway

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork"
	"github.com/rs/zerolog/log"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/action-kit/go/action_kit_sdk"
	"github.com/steadybit/extension-azure/common"
	extension_kit "github.com/steadybit/extension-kit"
	"github.com/steadybit/extension-kit/extbuild"
	"github.com/steadybit/extension-kit/extutil"
)

const NatGatewayDisassociateActionId = "com.steadybit.extension_azure.nat-gateway.disassociate-subnets"

// NatGatewayDisassociateState holds enough information to restore each subnet's NAT gateway association.
type NatGatewayDisassociateState struct {
	SubscriptionId    string
	ResourceGroupName string
	NatGatewayId      string
	NatGatewayName    string
	// SubnetRefs are the full ARM IDs of subnets currently associated with the NAT gateway at prepare time.
	// We re-fetch each subnet at stop time and restore only the NatGateway field, so concurrent edits to other
	// subnet fields by other operators are preserved.
	SubnetRefs []string
	// PendingDisassociations maps each subnet ref whose NAT gateway removal is still running in Azure to the
	// resume token of that subnet update.
	PendingDisassociations map[string]string
	// DisassociationReported is set once Status reported that the NAT gateway is removed from the subnets.
	DisassociationReported bool
}

type subnetsApi interface {
	Get(ctx context.Context, resourceGroupName string, virtualNetworkName string, subnetName string, options *armnetwork.SubnetsClientGetOptions) (armnetwork.SubnetsClientGetResponse, error)
	BeginCreateOrUpdate(ctx context.Context, resourceGroupName string, virtualNetworkName string, subnetName string, subnetParameters armnetwork.Subnet, options *armnetwork.SubnetsClientBeginCreateOrUpdateOptions) (*runtime.Poller[armnetwork.SubnetsClientCreateOrUpdateResponse], error)
}

const (
	// defaultStopTimeout bounds how long Stop waits for the re-association; the agent gives up on a request after 30 s.
	defaultStopTimeout  = 20 * time.Second
	defaultPollInterval = 2 * time.Second
)

type natGatewayDisassociateAttack struct {
	subnetsClientProvider func(subscriptionId string) (subnetsApi, error)
	// stopTimeout and pollInterval control how Stop waits for the re-association; zero means the defaults.
	stopTimeout  time.Duration
	pollInterval time.Duration
}

var _ action_kit_sdk.ActionWithStatus[NatGatewayDisassociateState] = (*natGatewayDisassociateAttack)(nil)
var _ action_kit_sdk.ActionWithStop[NatGatewayDisassociateState] = (*natGatewayDisassociateAttack)(nil)

func NewNatGatewayDisassociateAction() action_kit_sdk.ActionWithStop[NatGatewayDisassociateState] {
	return &natGatewayDisassociateAttack{
		subnetsClientProvider: func(subscriptionId string) (subnetsApi, error) {
			cred, err := common.ConnectionAzure()
			if err != nil {
				return nil, err
			}
			return armnetwork.NewSubnetsClient(subscriptionId, cred, nil)
		},
	}
}

func (a *natGatewayDisassociateAttack) NewEmptyState() NatGatewayDisassociateState {
	return NatGatewayDisassociateState{}
}

func (a *natGatewayDisassociateAttack) Describe() action_kit_api.ActionDescription {
	return action_kit_api.ActionDescription{
		Id:    NatGatewayDisassociateActionId,
		Label: "Disassociate NAT gateway",
		Description: "Disassociates the NAT gateway from all of its currently associated subnets to simulate an outbound-internet outage for the workloads in those subnets. " +
			"Each subnet's NAT gateway reference is restored on stop.",
		Version: extbuild.GetSemverVersionStringOrUnknown(),
		Icon:    new(targetIcon),
		TargetSelection: new(action_kit_api.TargetSelection{
			TargetType: TargetIDNatGateway,
			SelectionTemplates: new([]action_kit_api.TargetSelectionTemplate{
				{
					Label:       "NAT gateway name",
					Description: new("Find NAT gateway by name"),
					Query:       "azure.nat-gateway.name=\"\"",
				},
			}),
		}),
		Technology:  new("Azure"),
		Category:    new("NAT Gateway"),
		TimeControl: action_kit_api.TimeControlExternal,
		Kind:        action_kit_api.Attack,
		Parameters: []action_kit_api.ActionParameter{
			{
				Name:         "duration",
				Label:        "Duration",
				Description:  new("How long subnets remain disassociated. The associations are restored on stop."),
				Type:         action_kit_api.ActionParameterTypeDuration,
				DefaultValue: new("60s"),
				Order:        new(1),
				Required:     new(true),
			},
		},
		Status: &action_kit_api.MutatingEndpointReferenceWithCallInterval{
			CallInterval: new("5s"),
		},
		Stop: new(action_kit_api.MutatingEndpointReference{}),
	}
}

func (a *natGatewayDisassociateAttack) Prepare(_ context.Context, state *NatGatewayDisassociateState, request action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	state.SubscriptionId = mustHave(request.Target.Attributes, "azure.subscription.id")
	state.ResourceGroupName = mustHave(request.Target.Attributes, "azure.resource-group.name")
	state.NatGatewayName = mustHave(request.Target.Attributes, "azure.nat-gateway.name")
	if state.SubscriptionId == "" || state.ResourceGroupName == "" || state.NatGatewayName == "" {
		return nil, extension_kit.ToError("Target is missing one of: azure.subscription.id, azure.resource-group.name, azure.nat-gateway.name", nil)
	}
	state.NatGatewayId = fmt.Sprintf("/subscriptions/%s/resourceGroups/%s/providers/Microsoft.Network/natGateways/%s",
		state.SubscriptionId, state.ResourceGroupName, state.NatGatewayName)

	subnets := request.Target.Attributes["azure.nat-gateway.subnets"]
	if len(subnets) == 0 {
		return nil, extension_kit.ToError(fmt.Sprintf("NAT gateway %s currently has no associated subnets", state.NatGatewayName), nil)
	}
	state.SubnetRefs = append(state.SubnetRefs, subnets...)
	return &action_kit_api.PrepareResult{
		Messages: new([]action_kit_api.Message{{
			Level:   extutil.Ptr(action_kit_api.Info),
			Message: fmt.Sprintf("Will disassociate %d subnet(s) from NAT gateway %s", len(subnets), state.NatGatewayName),
		}}),
	}, nil
}

// Start requests the removal of the NAT gateway from each subnet. Status follows the subnet updates and reports
// once the NAT gateway is removed from all of them.
func (a *natGatewayDisassociateAttack) Start(ctx context.Context, state *NatGatewayDisassociateState) (*action_kit_api.StartResult, error) {
	client, err := a.subnetsClientProvider(state.SubscriptionId)
	if err != nil {
		return nil, extension_kit.ToError(fmt.Sprintf("Failed to initialize subnets client for subscription %s", state.SubscriptionId), err)
	}
	state.PendingDisassociations = map[string]string{}
	state.DisassociationReported = false
	requested := make([]string, 0, len(state.SubnetRefs))
	for _, ref := range state.SubnetRefs {
		rg, vnet, subnet, ok := parseSubnetID(ref)
		if !ok {
			log.Warn().Msgf("Skipping subnet ref with unrecognized format: %s", ref)
			continue
		}
		label := fmt.Sprintf("%s/%s", vnet, subnet)
		failedTitle := fmt.Sprintf("Failed to disassociate NAT gateway %q from subnet %q in resource group %q", state.NatGatewayName, label, rg)
		op, err := updateSubnetNatGateway(ctx, client, rg, vnet, subnet, nil)
		if err != nil {
			return nil, extension_kit.ToError(failedTitle, err)
		}
		if op.Done() {
			if err := op.Result(ctx); err != nil {
				return nil, extension_kit.ToError(failedTitle, err)
			}
		} else {
			token, err := op.ResumeToken()
			if err != nil {
				return nil, extension_kit.ToError(fmt.Sprintf("Failed to follow the removal of NAT gateway %q from subnet %q", state.NatGatewayName, label), err)
			}
			state.PendingDisassociations[ref] = token
		}
		requested = append(requested, label)
	}
	if len(state.PendingDisassociations) == 0 {
		state.DisassociationReported = true
		return &action_kit_api.StartResult{
			Messages: infoMessage(fmt.Sprintf("NAT gateway %q removed from subnet(s) %s.", state.NatGatewayName, quoteAll(requested))),
		}, nil
	}
	return &action_kit_api.StartResult{
		Messages: infoMessage(fmt.Sprintf("Removal of NAT gateway %q from subnet(s) %s requested; waiting for Azure to complete it.", state.NatGatewayName, quoteAll(requested))),
	}, nil
}

// Status follows the subnet updates of Start. Once all are done, it reports once that the NAT gateway is removed
// from the subnets. The step itself ends with its duration.
func (a *natGatewayDisassociateAttack) Status(ctx context.Context, state *NatGatewayDisassociateState) (*action_kit_api.StatusResult, error) {
	if state.DisassociationReported || len(state.PendingDisassociations) == 0 {
		return &action_kit_api.StatusResult{Completed: false}, nil
	}
	client, err := a.subnetsClientProvider(state.SubscriptionId)
	if err != nil {
		return nil, extension_kit.ToError(fmt.Sprintf("Failed to initialize subnets client for subscription %s", state.SubscriptionId), err)
	}
	removed := make([]string, 0, len(state.SubnetRefs))
	for _, ref := range state.SubnetRefs {
		rg, vnet, subnet, ok := parseSubnetID(ref)
		if !ok {
			continue
		}
		label := fmt.Sprintf("%s/%s", vnet, subnet)
		removed = append(removed, label)
		token, pending := state.PendingDisassociations[ref]
		if !pending {
			continue
		}
		op, err := common.ToOperation(client.BeginCreateOrUpdate(ctx, rg, vnet, subnet, armnetwork.Subnet{}, &armnetwork.SubnetsClientBeginCreateOrUpdateOptions{ResumeToken: token}))
		if err != nil {
			return nil, extension_kit.ToError(fmt.Sprintf("Failed to resume following the removal of NAT gateway %q from subnet %q", state.NatGatewayName, label), err)
		}
		done, err := common.PollOnce(ctx, op)
		if !done {
			if err != nil {
				return nil, extension_kit.ToError(fmt.Sprintf("Failed to read the state of the removal of NAT gateway %q from subnet %q", state.NatGatewayName, label), err)
			}
			continue
		}
		if err != nil {
			return nil, extension_kit.ToError(fmt.Sprintf("Failed to disassociate NAT gateway %q from subnet %q in resource group %q", state.NatGatewayName, label, rg), err)
		}
		delete(state.PendingDisassociations, ref)
	}
	if len(state.PendingDisassociations) > 0 {
		return &action_kit_api.StatusResult{Completed: false}, nil
	}
	state.DisassociationReported = true
	return &action_kit_api.StatusResult{
		Completed: false,
		Messages:  infoMessage(fmt.Sprintf("NAT gateway %q removed from subnet(s) %s.", state.NatGatewayName, quoteAll(removed))),
	}, nil
}

type subnetUpdate struct {
	label string
	op    common.Operation
}

// Stop re-associates the NAT gateway with each subnet and waits for Azure to complete the subnet updates, at most
// for the stop timeout. An update still running then is reported as a warning; it goes on in Azure. An update
// Azure rejects or fails is returned as an error, so the agent retries the stop.
func (a *natGatewayDisassociateAttack) Stop(ctx context.Context, state *NatGatewayDisassociateState) (*action_kit_api.StopResult, error) {
	client, err := a.subnetsClientProvider(state.SubscriptionId)
	if err != nil {
		return nil, extension_kit.ToError(fmt.Sprintf("Failed to initialize subnets client for subscription %s", state.SubscriptionId), err)
	}
	ctx, cancel := context.WithTimeout(ctx, a.effectiveStopTimeout())
	defer cancel()

	pending := make([]subnetUpdate, 0, len(state.SubnetRefs))
	for _, ref := range state.SubnetRefs {
		rg, vnet, subnet, ok := parseSubnetID(ref)
		if !ok {
			continue
		}
		label := fmt.Sprintf("%s/%s", vnet, subnet)
		ngRef := &armnetwork.SubResource{ID: new(state.NatGatewayId)}
		op, err := updateSubnetNatGateway(ctx, client, rg, vnet, subnet, ngRef)
		if err != nil {
			log.Error().Err(err).Msgf("Failed to re-associate NAT gateway %s with subnet %s", state.NatGatewayName, label)
			return nil, extension_kit.ToError(fmt.Sprintf("Failed to re-associate NAT gateway %q with subnet %q", state.NatGatewayName, label), err)
		}
		pending = append(pending, subnetUpdate{label: label, op: op})
	}

	restored := make([]string, 0, len(pending))
	for len(pending) > 0 {
		running := make([]subnetUpdate, 0, len(pending))
		for _, u := range pending {
			done, err := common.PollOnce(ctx, u.op)
			switch {
			case done && err == nil:
				restored = append(restored, u.label)
			case ctx.Err() != nil:
				// the time limit was reached while reading the state; the update goes on in Azure
				running = append(running, u)
			case done:
				return nil, extension_kit.ToError(fmt.Sprintf("Failed to re-associate NAT gateway %q with subnet %q", state.NatGatewayName, u.label), err)
			case err != nil:
				return nil, extension_kit.ToError(fmt.Sprintf("Failed to read the state of the re-association of NAT gateway %q with subnet %q", state.NatGatewayName, u.label), err)
			default:
				running = append(running, u)
			}
		}
		pending = running
		if len(pending) == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return stillRunningResult(state.NatGatewayName, restored, pending), nil
		case <-time.After(a.effectivePollInterval()):
		}
	}
	return &action_kit_api.StopResult{
		Messages: infoMessage(fmt.Sprintf("NAT gateway %q re-associated with subnet(s) %s.", state.NatGatewayName, quoteAll(restored))),
	}, nil
}

func stillRunningResult(natGatewayName string, restored []string, running []subnetUpdate) *action_kit_api.StopResult {
	messages := action_kit_api.Messages{}
	if len(restored) > 0 {
		messages = append(messages, action_kit_api.Message{
			Level:   extutil.Ptr(action_kit_api.Info),
			Message: fmt.Sprintf("NAT gateway %q re-associated with subnet(s) %s.", natGatewayName, quoteAll(restored)),
		})
	}
	labels := make([]string, 0, len(running))
	for _, u := range running {
		labels = append(labels, u.label)
	}
	messages = append(messages, action_kit_api.Message{
		Level:   extutil.Ptr(action_kit_api.Warn),
		Message: fmt.Sprintf("Re-association of NAT gateway %q with subnet(s) %s is still running in Azure.", natGatewayName, quoteAll(labels)),
	})
	return &action_kit_api.StopResult{Messages: &messages}
}

func (a *natGatewayDisassociateAttack) effectiveStopTimeout() time.Duration {
	if a.stopTimeout > 0 {
		return a.stopTimeout
	}
	return defaultStopTimeout
}

func (a *natGatewayDisassociateAttack) effectivePollInterval() time.Duration {
	if a.pollInterval > 0 {
		return a.pollInterval
	}
	return defaultPollInterval
}

// updateSubnetNatGateway re-fetches the subnet and PUTs it back with only the NatGateway reference modified.
// This preserves any concurrent edits to other subnet properties (NSG, address prefixes, route tables, etc.).
// It returns the running subnet update.
func updateSubnetNatGateway(ctx context.Context, client subnetsApi, rg, vnet, subnet string, natGateway *armnetwork.SubResource) (common.Operation, error) {
	current, err := client.Get(ctx, rg, vnet, subnet, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to get subnet %s/%s in %s: %w", vnet, subnet, rg, err)
	}
	if current.Subnet.Properties == nil {
		current.Subnet.Properties = &armnetwork.SubnetPropertiesFormat{}
	}
	current.Subnet.Properties.NatGateway = natGateway
	op, err := common.ToOperation(client.BeginCreateOrUpdate(ctx, rg, vnet, subnet, current.Subnet, nil))
	if err != nil {
		return nil, fmt.Errorf("failed to update subnet %s/%s in %s: %w", vnet, subnet, rg, err)
	}
	return op, nil
}

func quoteAll(values []string) string {
	quoted := make([]string, 0, len(values))
	for _, v := range values {
		quoted = append(quoted, fmt.Sprintf("%q", v))
	}
	return strings.Join(quoted, ", ")
}

func infoMessage(message string) *action_kit_api.Messages {
	return &action_kit_api.Messages{{
		Level:   extutil.Ptr(action_kit_api.Info),
		Message: message,
	}}
}

// parseSubnetID extracts (resourceGroup, virtualNetworkName, subnetName) from an ARM subnet resource ID like
// /subscriptions/<sub>/resourceGroups/<rg>/providers/Microsoft.Network/virtualNetworks/<vnet>/subnets/<subnet>
func parseSubnetID(id string) (rg, vnet, subnet string, ok bool) {
	parts := strings.Split(strings.TrimPrefix(id, "/"), "/")
	for i := 0; i+1 < len(parts); i++ {
		switch strings.ToLower(parts[i]) {
		case "resourcegroups":
			rg = parts[i+1]
		case "virtualnetworks":
			vnet = parts[i+1]
		case "subnets":
			subnet = parts[i+1]
		}
	}
	if rg == "" || vnet == "" || subnet == "" {
		return "", "", "", false
	}
	return rg, vnet, subnet, true
}

func mustHave(attrs map[string][]string, key string) string {
	v, ok := attrs[key]
	if !ok || len(v) == 0 {
		return ""
	}
	return v[0]
}
