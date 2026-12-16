/*
 * Copyright 2025 steadybit GmbH. All rights reserved.
 */

package extnatgateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/extension-azure/common"
	"github.com/steadybit/extension-azure/common/pollertest"
	"github.com/steadybit/extension-kit/extutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// --- mock ---

type subnetsApiMock struct {
	mock.Mock
}

func (m *subnetsApiMock) Get(ctx context.Context, resourceGroupName string, virtualNetworkName string, subnetName string, options *armnetwork.SubnetsClientGetOptions) (armnetwork.SubnetsClientGetResponse, error) {
	args := m.Called(ctx, resourceGroupName, virtualNetworkName, subnetName, options)
	if args.Get(0) == nil {
		return armnetwork.SubnetsClientGetResponse{}, args.Error(1)
	}
	return *args.Get(0).(*armnetwork.SubnetsClientGetResponse), args.Error(1)
}

func (m *subnetsApiMock) BeginCreateOrUpdate(ctx context.Context, resourceGroupName string, virtualNetworkName string, subnetName string, subnetParameters armnetwork.Subnet, options *armnetwork.SubnetsClientBeginCreateOrUpdateOptions) (*runtime.Poller[armnetwork.SubnetsClientCreateOrUpdateResponse], error) {
	resumeToken := ""
	if options != nil {
		resumeToken = options.ResumeToken
	}
	args := m.Called(ctx, resourceGroupName, virtualNetworkName, subnetName, subnetParameters, resumeToken)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*runtime.Poller[armnetwork.SubnetsClientCreateOrUpdateResponse]), args.Error(1)
}

// --- helpers ---

func newAttack(client *subnetsApiMock) *natGatewayDisassociateAttack {
	return &natGatewayDisassociateAttack{
		subnetsClientProvider: func(string) (subnetsApi, error) { return client, nil },
	}
}

func subnetIDFor(subnet string) string {
	return "/subscriptions/sub-1/resourceGroups/rg-1/providers/Microsoft.Network/virtualNetworks/vnet-1/subnets/" + subnet
}

func prepareReqWithSubnets(natGwName string, subnetIDs ...string) action_kit_api.PrepareActionRequestBody {
	return extutil.JsonMangle(action_kit_api.PrepareActionRequestBody{
		Config: map[string]any{"duration": "60s"},
		Target: new(action_kit_api.Target{
			Attributes: map[string][]string{
				"azure.subscription.id":     {"sub-1"},
				"azure.resource-group.name": {"rg-1"},
				"azure.nat-gateway.name":    {natGwName},
				"azure.nat-gateway.subnets": subnetIDs,
			},
		}),
	})
}

// subnetResp helps build a SubnetsClientGetResponse with a NatGateway reference set.
func subnetRespWithNatGateway(natGwID string) *armnetwork.SubnetsClientGetResponse {
	return &armnetwork.SubnetsClientGetResponse{
		Subnet: armnetwork.Subnet{
			Properties: &armnetwork.SubnetPropertiesFormat{
				NatGateway: &armnetwork.SubResource{ID: new(natGwID)},
			},
		},
	}
}

type subnetUpdateResponse = armnetwork.SubnetsClientCreateOrUpdateResponse

func running(pollsUntilDone int, errorMessage string) *runtime.Poller[subnetUpdateResponse] {
	return pollertest.Running[subnetUpdateResponse](pollsUntilDone, errorMessage)
}

func done(errorMessage string) *runtime.Poller[subnetUpdateResponse] {
	return pollertest.Done[subnetUpdateResponse](errorMessage)
}

func messageTexts(m *action_kit_api.Messages) []string {
	if m == nil {
		return nil
	}
	texts := make([]string, 0, len(*m))
	for _, msg := range *m {
		texts = append(texts, string(*msg.Level)+": "+msg.Message)
	}
	return texts
}

func startedState(pending map[string]string) NatGatewayDisassociateState {
	return NatGatewayDisassociateState{
		SubscriptionId:         "sub-1",
		ResourceGroupName:      "rg-1",
		NatGatewayName:         "ngw-1",
		NatGatewayId:           "/subscriptions/sub-1/resourceGroups/rg-1/providers/Microsoft.Network/natGateways/ngw-1",
		SubnetRefs:             []string{subnetIDFor("snet-a"), subnetIDFor("snet-b")},
		PendingDisassociations: pending,
	}
}

// --- tests ---

func TestPrepare_HappyPath_CapturesSubnetRefs(t *testing.T) {
	a := newAttack(new(subnetsApiMock))
	state := NatGatewayDisassociateState{}
	_, err := a.Prepare(context.Background(), &state, prepareReqWithSubnets("ngw-1", subnetIDFor("snet-a"), subnetIDFor("snet-b")))
	require.NoError(t, err)
	assert.Equal(t, "ngw-1", state.NatGatewayName)
	assert.Equal(t, "sub-1", state.SubscriptionId)
	assert.Equal(t, "rg-1", state.ResourceGroupName)
	assert.Equal(t, []string{subnetIDFor("snet-a"), subnetIDFor("snet-b")}, state.SubnetRefs)
	assert.Equal(t,
		"/subscriptions/sub-1/resourceGroups/rg-1/providers/Microsoft.Network/natGateways/ngw-1",
		state.NatGatewayId)
}

func TestPrepare_RejectsEmptySubnets(t *testing.T) {
	// If the NAT GW is not currently associated with any subnet, the attack would be a no-op —
	// reject at Prepare with a clear error.
	a := newAttack(new(subnetsApiMock))
	state := NatGatewayDisassociateState{}
	_, err := a.Prepare(context.Background(), &state, prepareReqWithSubnets("ngw-1"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no associated subnets")
}

func TestStart_DisassociatesEachSubnet(t *testing.T) {
	client := new(subnetsApiMock)
	// Get returns current subnet (with NAT GW set); BeginCreateOrUpdate must be called with NatGateway=nil.
	client.On("Get", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything).
		Return(subnetRespWithNatGateway("ngw-id"), nil)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-a",
		mock.MatchedBy(func(s armnetwork.Subnet) bool {
			return s.Properties != nil && s.Properties.NatGateway == nil
		}), "").Return(running(1, ""), nil)

	a := newAttack(client)
	state := NatGatewayDisassociateState{
		SubscriptionId:    "sub-1",
		ResourceGroupName: "rg-1",
		NatGatewayName:    "ngw-1",
		SubnetRefs:        []string{subnetIDFor("snet-a")},
	}
	result, err := a.Start(context.Background(), &state)
	require.NoError(t, err)
	assert.Equal(t, []string{`info: Removal of NAT gateway "ngw-1" from subnet(s) "vnet-1/snet-a" requested; waiting for Azure to complete it.`}, messageTexts(result.Messages))
	assert.NotEmpty(t, state.PendingDisassociations[subnetIDFor("snet-a")])
	assert.False(t, state.DisassociationReported)
	client.AssertExpectations(t)
}

func TestStart_DoneRightAway(t *testing.T) {
	client := new(subnetsApiMock)
	client.On("Get", mock.Anything, "rg-1", "vnet-1", mock.Anything, mock.Anything).
		Return(subnetRespWithNatGateway("ngw-id"), nil)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", mock.Anything, mock.Anything, "").Return(done(""), nil)

	state := startedState(nil)
	result, err := newAttack(client).Start(context.Background(), &state)
	require.NoError(t, err)
	assert.Equal(t, []string{`info: NAT gateway "ngw-1" removed from subnet(s) "vnet-1/snet-a", "vnet-1/snet-b".`}, messageTexts(result.Messages))
	assert.Empty(t, state.PendingDisassociations)
	assert.True(t, state.DisassociationReported)
}

func TestStart_FailedRightAway(t *testing.T) {
	client := new(subnetsApiMock)
	client.On("Get", mock.Anything, "rg-1", "vnet-1", mock.Anything, mock.Anything).
		Return(subnetRespWithNatGateway("ngw-id"), nil)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", mock.Anything, mock.Anything, "").Return(done("InUseSubnetCannotBeUpdated"), nil)

	state := startedState(nil)
	_, err := newAttack(client).Start(context.Background(), &state)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to disassociate NAT gateway "ngw-1" from subnet "vnet-1/snet-a"`)
	assert.Contains(t, err.Error(), "InUseSubnetCannotBeUpdated")
}

func TestStatus_Running(t *testing.T) {
	client := new(subnetsApiMock)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything, "token-a").Return(running(2, ""), nil)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-b", mock.Anything, "token-b").Return(running(1, ""), nil)

	state := startedState(map[string]string{subnetIDFor("snet-a"): "token-a", subnetIDFor("snet-b"): "token-b"})
	result, err := newAttack(client).Status(context.Background(), &state)
	require.NoError(t, err)
	assert.False(t, result.Completed)
	assert.Nil(t, result.Messages)
	assert.Equal(t, map[string]string{subnetIDFor("snet-a"): "token-a"}, state.PendingDisassociations)
	assert.False(t, state.DisassociationReported)
	client.AssertExpectations(t)
}

func TestStatus_DoneOkIsReportedOnce(t *testing.T) {
	client := new(subnetsApiMock)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything, "token-a").Return(running(1, ""), nil).Once()

	state := startedState(map[string]string{subnetIDFor("snet-a"): "token-a"})
	a := newAttack(client)
	result, err := a.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.False(t, result.Completed)
	assert.Equal(t, []string{`info: NAT gateway "ngw-1" removed from subnet(s) "vnet-1/snet-a", "vnet-1/snet-b".`}, messageTexts(result.Messages))
	assert.True(t, state.DisassociationReported)

	result, err = a.Status(context.Background(), &state)
	require.NoError(t, err)
	assert.False(t, result.Completed)
	assert.Nil(t, result.Messages)
	client.AssertExpectations(t)
}

func TestStatus_DoneFailed(t *testing.T) {
	client := new(subnetsApiMock)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything, "token-a").Return(running(1, "Canceled"), nil)

	state := startedState(map[string]string{subnetIDFor("snet-a"): "token-a"})
	_, err := newAttack(client).Status(context.Background(), &state)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to disassociate NAT gateway "ngw-1" from subnet "vnet-1/snet-a"`)
	assert.Contains(t, err.Error(), "Canceled")
}

func reassociatingClient(pollers map[string]*runtime.Poller[subnetUpdateResponse]) *subnetsApiMock {
	client := new(subnetsApiMock)
	client.On("Get", mock.Anything, "rg-1", "vnet-1", mock.Anything, mock.Anything).
		Return(&armnetwork.SubnetsClientGetResponse{Subnet: armnetwork.Subnet{Properties: &armnetwork.SubnetPropertiesFormat{}}}, nil)
	for subnet, p := range pollers {
		client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", subnet, mock.Anything, "").Return(p, nil)
	}
	return client
}

func TestStop_WaitsForTheReassociation(t *testing.T) {
	client := reassociatingClient(map[string]*runtime.Poller[subnetUpdateResponse]{"snet-a": running(2, ""), "snet-b": running(1, "")})
	a := newAttack(client)
	a.pollInterval = time.Millisecond

	state := startedState(nil)
	result, err := a.Stop(context.Background(), &state)
	require.NoError(t, err)
	assert.Equal(t, []string{`info: NAT gateway "ngw-1" re-associated with subnet(s) "vnet-1/snet-b", "vnet-1/snet-a".`}, messageTexts(result.Messages))
}

func TestStop_ReassociationFailed(t *testing.T) {
	client := reassociatingClient(map[string]*runtime.Poller[subnetUpdateResponse]{"snet-a": running(1, "AnotherOperationInProgress"), "snet-b": running(1, "")})
	a := newAttack(client)
	a.pollInterval = time.Millisecond

	state := startedState(nil)
	_, err := a.Stop(context.Background(), &state)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to re-associate NAT gateway "ngw-1" with subnet "vnet-1/snet-a"`)
	assert.Contains(t, err.Error(), "AnotherOperationInProgress")
}

func TestStop_StillRunningAtTheTimeLimitIsAnError(t *testing.T) {
	client := reassociatingClient(map[string]*runtime.Poller[subnetUpdateResponse]{"snet-a": running(1_000_000, ""), "snet-b": running(1, "")})
	a := newAttack(client)
	a.pollInterval = time.Millisecond
	a.stopTimeout = 50 * time.Millisecond

	state := startedState(nil)
	result, err := a.Stop(context.Background(), &state)
	require.Error(t, err)
	assert.Nil(t, result)
	assert.Contains(t, err.Error(), `Failed to re-associate NAT gateway "ngw-1" with subnet(s) "vnet-1/snet-a" within 50ms`)
	assert.Contains(t, err.Error(), `the re-association is still running in Azure; already re-associated: "vnet-1/snet-b"`)
}

func TestStop_TimeLimitAppliesToWaitingOnly(t *testing.T) {
	// The requests are sent with the incoming context; only the polling afterwards is bounded.
	noDeadline := mock.MatchedBy(func(ctx context.Context) bool {
		_, hasDeadline := ctx.Deadline()
		return !hasDeadline
	})
	client := new(subnetsApiMock)
	client.On("Get", noDeadline, "rg-1", "vnet-1", mock.Anything, mock.Anything).
		Return(&armnetwork.SubnetsClientGetResponse{Subnet: armnetwork.Subnet{Properties: &armnetwork.SubnetPropertiesFormat{}}}, nil)
	client.On("BeginCreateOrUpdate", noDeadline, "rg-1", "vnet-1", mock.Anything, mock.Anything, "").Return(running(1, ""), nil)
	a := newAttack(client)
	a.pollInterval = time.Millisecond
	a.stopTimeout = 50 * time.Millisecond

	state := startedState(nil)
	_, err := a.Stop(context.Background(), &state)
	require.NoError(t, err)
	client.AssertExpectations(t)
}

func TestStop_BudgetUsedUpWhileSendingTheUpdates(t *testing.T) {
	client := new(subnetsApiMock)
	client.On("Get", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything).
		After(30*time.Millisecond).
		Return(&armnetwork.SubnetsClientGetResponse{Subnet: armnetwork.Subnet{Properties: &armnetwork.SubnetPropertiesFormat{}}}, nil)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything, "").Return(running(1, ""), nil)
	a := newAttack(client)
	a.pollInterval = time.Millisecond
	a.stopTimeout = 20 * time.Millisecond

	state := startedState(nil)
	_, err := a.Stop(context.Background(), &state)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to re-associate NAT gateway "ngw-1" with subnet(s) "vnet-1/snet-a", "vnet-1/snet-b" within 20ms`)
	assert.Contains(t, err.Error(), "the time was up before the updates of all subnets were sent")
	// the second subnet is not requested any more
	client.AssertNotCalled(t, "Get", mock.Anything, "rg-1", "vnet-1", "snet-b", mock.Anything)
	client.AssertExpectations(t)
}

func TestStop_BudgetCountsFromTheStartOfStop(t *testing.T) {
	client := new(subnetsApiMock)
	client.On("Get", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything).
		After(300*time.Millisecond).
		Return(&armnetwork.SubnetsClientGetResponse{Subnet: armnetwork.Subnet{Properties: &armnetwork.SubnetPropertiesFormat{}}}, nil)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything, "").Return(running(1_000_000, ""), nil)
	a := newAttack(client)
	a.pollInterval = time.Millisecond
	a.stopTimeout = 400 * time.Millisecond

	state := startedState(nil)
	state.SubnetRefs = []string{subnetIDFor("snet-a")}
	started := time.Now()
	_, err := a.Stop(context.Background(), &state)
	elapsed := time.Since(started)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "the re-association is still running in Azure")
	// the waiting only gets what the request left of the budget: about 400ms in total, not 300ms + another
	// full 400ms. The bound leaves room for a slow CI runner.
	assert.Less(t, elapsed, 600*time.Millisecond)
}

func TestStop_ReadErrorsAreToleratedTwice(t *testing.T) {
	client := reassociatingClient(map[string]*runtime.Poller[subnetUpdateResponse]{
		"snet-a": pollertest.Flaky[subnetUpdateResponse](2, 1, "timeout"),
		"snet-b": running(1, ""),
	})
	a := newAttack(client)
	a.pollInterval = time.Millisecond

	state := startedState(nil)
	result, err := a.Stop(context.Background(), &state)
	require.NoError(t, err)
	assert.Equal(t, []string{`info: NAT gateway "ngw-1" re-associated with subnet(s) "vnet-1/snet-b", "vnet-1/snet-a".`}, messageTexts(result.Messages))
}

func TestStop_ThirdReadErrorInARowIsAnError(t *testing.T) {
	client := reassociatingClient(map[string]*runtime.Poller[subnetUpdateResponse]{
		"snet-a": pollertest.Unreadable[subnetUpdateResponse]("timeout"),
		"snet-b": running(1, ""),
	})
	a := newAttack(client)
	a.pollInterval = time.Millisecond

	state := startedState(nil)
	_, err := a.Stop(context.Background(), &state)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to read the state of the re-association of NAT gateway "ngw-1" with subnet "vnet-1/snet-a"`)
}

func TestStatus_ReadErrorsAreToleratedTwice(t *testing.T) {
	client := new(subnetsApiMock)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything, "token-a").
		Return(pollertest.Unreadable[subnetUpdateResponse]("timeout"), nil)
	a := newAttack(client)
	state := startedState(map[string]string{subnetIDFor("snet-a"): "token-a"})

	for i := 1; i < common.MaxConsecutiveReadErrors; i++ {
		result, err := a.Status(context.Background(), &state)
		require.NoError(t, err)
		assert.False(t, result.Completed)
		assert.Nil(t, result.Messages)
		assert.Equal(t, i, state.ReadErrors)
	}

	_, err := a.Status(context.Background(), &state)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `Failed to read the state of the removal of NAT gateway "ngw-1" from subnet "vnet-1/snet-a"`)
}

func TestStatus_SuccessfulReadResetsReadErrors(t *testing.T) {
	client := new(subnetsApiMock)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything, "token-a").Return(running(2, ""), nil)
	state := startedState(map[string]string{subnetIDFor("snet-a"): "token-a"})
	state.ReadErrors = common.MaxConsecutiveReadErrors - 1

	result, err := newAttack(client).Status(context.Background(), &state)
	require.NoError(t, err)
	assert.False(t, result.Completed)
	assert.Equal(t, 0, state.ReadErrors)
}

func TestStop_ReassociatesEachSubnet(t *testing.T) {
	client := new(subnetsApiMock)
	// Subnet has been disassociated (NatGateway=nil) at Start; Stop must put it back.
	client.On("Get", mock.Anything, "rg-1", "vnet-1", "snet-a", mock.Anything).
		Return(&armnetwork.SubnetsClientGetResponse{Subnet: armnetwork.Subnet{Properties: &armnetwork.SubnetPropertiesFormat{}}}, nil)
	wantNgID := "/subscriptions/sub-1/resourceGroups/rg-1/providers/Microsoft.Network/natGateways/ngw-1"
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-a",
		mock.MatchedBy(func(s armnetwork.Subnet) bool {
			return s.Properties != nil &&
				s.Properties.NatGateway != nil &&
				s.Properties.NatGateway.ID != nil &&
				*s.Properties.NatGateway.ID == wantNgID
		}), "").Return(done(""), nil)

	a := newAttack(client)
	state := NatGatewayDisassociateState{
		SubscriptionId:    "sub-1",
		ResourceGroupName: "rg-1",
		NatGatewayName:    "ngw-1",
		NatGatewayId:      wantNgID,
		SubnetRefs:        []string{subnetIDFor("snet-a")},
	}
	_, err := a.Stop(context.Background(), &state)
	require.NoError(t, err)
	client.AssertExpectations(t)
}

func TestStart_PropagatesError(t *testing.T) {
	client := new(subnetsApiMock)
	client.On("Get", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, errors.New("ARM 403 Forbidden"))

	a := newAttack(client)
	state := NatGatewayDisassociateState{
		SubscriptionId: "sub-1", ResourceGroupName: "rg-1",
		NatGatewayName: "ngw-1",
		SubnetRefs:     []string{subnetIDFor("snet-a")},
	}
	_, err := a.Start(context.Background(), &state)
	require.Error(t, err)
}

func TestStart_SkipsUnparseableSubnetRefs(t *testing.T) {
	// If we somehow end up with a malformed subnet ID, Start should skip it gracefully rather than
	// fail the whole attack — at least the valid subnets get disassociated.
	client := new(subnetsApiMock)
	client.On("Get", mock.Anything, "rg-1", "vnet-1", "snet-valid", mock.Anything).
		Return(subnetRespWithNatGateway("ngw-id"), nil)
	client.On("BeginCreateOrUpdate", mock.Anything, "rg-1", "vnet-1", "snet-valid", mock.Anything, "").
		Return(running(1, ""), nil)

	a := newAttack(client)
	state := NatGatewayDisassociateState{
		SubscriptionId:    "sub-1",
		ResourceGroupName: "rg-1",
		NatGatewayName:    "ngw-1",
		SubnetRefs:        []string{"not-a-valid-arm-id", subnetIDFor("snet-valid")},
	}
	_, err := a.Start(context.Background(), &state)
	require.NoError(t, err)
	client.AssertExpectations(t)
}
