/*
 * Copyright 2025 steadybit GmbH. All rights reserved.
 */

package extnatgateway

import (
	"context"
	"errors"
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
	// ReadErrors counts the Status calls in a row in which reading the state of a subnet update failed.
	ReadErrors int
}

type subnetsApi interface {
	Get(ctx context.Context, resourceGroupName string, virtualNetworkName string, subnetName string, options *armnetwork.SubnetsClientGetOptions) (armnetwork.SubnetsClientGetResponse, error)
	BeginCreateOrUpdate(ctx context.Context, resourceGroupName string, virtualNetworkName string, subnetName string, subnetParameters armnetwork.Subnet, options *armnetwork.SubnetsClientBeginCreateOrUpdateOptions) (*runtime.Poller[armnetwork.SubnetsClientCreateOrUpdateResponse], error)
}

const (
	// defaultStopTimeout is the overall budget of Stop, from its start: sending the subnet updates and waiting for
	// them. It stays below the 30 s after which the agent gives up on a request.
	defaultStopTimeout  = 25 * time.Second
	defaultPollInterval = 2 * time.Second
)

type natGatewayDisassociateAttack struct {
	subnetsClientProvider func(subscriptionId string) (subnetsApi, error)
	// stopTimeout (the overall budget of Stop) and pollInterval control how Stop waits for the re-association;
	// zero means the defaults.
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
	var readErr error
	var readErrName string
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
			if err != nil && readErr == nil {
				readErr = err
				readErrName = fmt.Sprintf("removal of NAT gateway %q from subnet %q", state.NatGatewayName, label)
			}
			continue
		}
		if err != nil {
			return nil, extension_kit.ToError(fmt.Sprintf("Failed to disassociate NAT gateway %q from subnet %q in resource group %q", state.NatGatewayName, label, rg), err)
		}
		delete(state.PendingDisassociations, ref)
	}
	if readErr != nil {
		if !common.TolerateReadError(&state.ReadErrors, readErrName, readErr) {
			return nil, extension_kit.ToError(fmt.Sprintf("Failed to read the state of the %s", readErrName), readErr)
		}
		return &action_kit_api.StatusResult{Completed: false}, nil
	}
	state.ReadErrors = 0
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
	label      string
	op         common.Operation
	readErrors int
}

// Stop re-associates the NAT gateway with each subnet and waits for Azure to complete the subnet updates, all
// within the stop timeout counted from the start of Stop. An update Azure rejects or fails, or one not confirmed
// done when the time is up, is returned as an error, so the agent retries the stop; the retry sends the
// idempotent update again and waits again.
func (a *natGatewayDisassociateAttack) Stop(ctx context.Context, state *NatGatewayDisassociateState) (*action_kit_api.StopResult, error) {
	timeout := a.effectiveStopTimeout()
	deadline := time.Now().Add(timeout)
	client, err := a.subnetsClientProvider(state.SubscriptionId)
	if err != nil {
		return nil, extension_kit.ToError(fmt.Sprintf("Failed to initialize subnets client for subscription %s", state.SubscriptionId), err)
	}

	type subnetRef struct{ rg, vnet, subnet, label string }
	refs := make([]subnetRef, 0, len(state.SubnetRefs))
	for _, ref := range state.SubnetRefs {
		if rg, vnet, subnet, ok := parseSubnetID(ref); ok {
			refs = append(refs, subnetRef{rg: rg, vnet: vnet, subnet: subnet, label: fmt.Sprintf("%s/%s", vnet, subnet)})
		}
	}

	// The requests use the incoming context, so a request is never cut off; the budget is checked between them.
	pending := make([]*subnetUpdate, 0, len(refs))
	for i, r := range refs {
		if !time.Now().Before(deadline) {
			notDone := labelsOf(pending)
			for _, rest := range refs[i:] {
				notDone = append(notDone, rest.label)
			}
			return nil, stillRunningError(state.NatGatewayName, timeout, "the time was up before the updates of all subnets were sent", nil, notDone)
		}
		ngRef := &armnetwork.SubResource{ID: new(state.NatGatewayId)}
		op, err := updateSubnetNatGateway(ctx, client, r.rg, r.vnet, r.subnet, ngRef)
		if err != nil {
			log.Error().Err(err).Msgf("Failed to re-associate NAT gateway %s with subnet %s", state.NatGatewayName, r.label)
			return nil, extension_kit.ToError(fmt.Sprintf("Failed to re-associate NAT gateway %q with subnet %q", state.NatGatewayName, r.label), err)
		}
		pending = append(pending, &subnetUpdate{label: r.label, op: op})
	}

	pollCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	restored := make([]string, 0, len(pending))
	for len(pending) > 0 {
		running := make([]*subnetUpdate, 0, len(pending))
		for _, u := range pending {
			done, err := common.PollOnce(pollCtx, u.op)
			switch {
			case done && err == nil:
				restored = append(restored, u.label)
			case pollCtx.Err() != nil:
				// the time was up while reading the state; the update goes on in Azure
				running = append(running, u)
			case done:
				return nil, extension_kit.ToError(fmt.Sprintf("Failed to re-associate NAT gateway %q with subnet %q", state.NatGatewayName, u.label), err)
			case err != nil:
				// tolerated within this call only: the call still ends with an error unless the update is confirmed done
				name := fmt.Sprintf("re-association of NAT gateway %q with subnet %q", state.NatGatewayName, u.label)
				if !common.TolerateReadError(&u.readErrors, name, err) {
					return nil, extension_kit.ToError(fmt.Sprintf("Failed to read the state of the %s", name), err)
				}
				running = append(running, u)
			default:
				u.readErrors = 0
				running = append(running, u)
			}
		}
		pending = running
		if len(pending) == 0 {
			break
		}
		select {
		case <-pollCtx.Done():
			return nil, stillRunningError(state.NatGatewayName, timeout, "the re-association is still running in Azure", restored, labelsOf(pending))
		case <-time.After(a.effectivePollInterval()):
		}
	}
	return &action_kit_api.StopResult{
		Messages: infoMessage(fmt.Sprintf("NAT gateway %q re-associated with subnet(s) %s.", state.NatGatewayName, quoteAll(restored))),
	}, nil
}

func labelsOf(updates []*subnetUpdate) []string {
	labels := make([]string, 0, len(updates))
	for _, u := range updates {
		labels = append(labels, u.label)
	}
	return labels
}

// stillRunningError reports subnets whose re-association isn't confirmed done when the stop timeout is up.
func stillRunningError(natGatewayName string, timeout time.Duration, reason string, restored, notDone []string) error {
	detail := errors.New(reason)
	if len(restored) > 0 {
		detail = fmt.Errorf("%s; already re-associated: %s", reason, quoteAll(restored))
	}
	return extension_kit.ToError(fmt.Sprintf("Failed to re-associate NAT gateway %q with subnet(s) %s within %s", natGatewayName, quoteAll(notDone), timeout), detail)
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
