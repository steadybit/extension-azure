# Changelog

## Unreleased

- fix: release binaries are no longer built with coverage instrumentation; it was meant for e2e test builds only
- feat(chart): optional NetworkPolicy that only admits the Steadybit agent to the extension port (`networkPolicy.create` or `global.networkPolicy.create`, off by default)

## v1.4.0

- feat: the "Change virtual machine state", "Change scale set instance state", "Trigger AKS instance termination" and "Trigger Cosmos DB failover" attacks tell whether Azure is still working on the request or has already completed it, and report an error if the operation has already failed when Azure answers. They still don't wait for the operation
- feat: the "Disassociate NAT gateway" attack reports that the NAT gateway is removed from the subnets once Azure has completed the subnet change, and reports an error if Azure reports one for it
- feat: on stop, the "Disassociate NAT gateway" attack waits up to about 25 seconds in total for the re-association and reports an error if it isn't done by then, so the agent retries the stop
- feat: while the step runs, the "Disassociate NAT gateway" attack reports an error only after three failed reads of the operation's state in a row, so a transient Azure API error doesn't end the step
- feat: to follow the change, a custom role for the "Disassociate NAT gateway" attack needs `Microsoft.Network/locations/operations/read`; see [Permissions](https://github.com/steadybit/extension-azure#permissions)

### Dependency updates

- github.com/Azure/azure-sdk-for-go/sdk/azcore v1.24.0 → v1.24.1
- github.com/Azure/azure-sdk-for-go/sdk/internal v1.13.0 → v1.13.1
- github.com/golang-jwt/jwt/v5 v5.3.1 → v5.4.0
- github.com/steadybit/action-kit/go/action_kit_test v1.4.17 → v1.4.19
- github.com/steadybit/discovery-kit/go/discovery_kit_api v1.8.0 → v1.9.0
- golang.org/x/crypto v0.59.0 → v0.60.0
- golang.org/x/net v0.63.0 → v0.64.0
- k8s.io/api v0.37.2 → v0.37.3
- k8s.io/apimachinery v0.37.2 → v0.37.3
- k8s.io/client-go v0.37.2 → v0.37.3
- k8s.io/streaming v0.37.2 → v0.37.3

## v1.3.22

- fix: hints and error details state the fact or the next step directly, without "please"
- fix: texts quote values and labels with double quotes instead of single quotes
- fix: prefill query labels name what the query is filled with, without a leading "By" (e.g. "Prefill query with: Cluster and node pool name")
- fix: the scale set instance action is called "Change scale set instance state", not like the VM action, and its errors name the scale set and the instance
- fix: "Trigger terminate AKS instances" is now "Trigger AKS instance termination"
- fix: the Azure Functions and Container Apps "Fill diskspace" actions are now called "Fill disk", like the other fill disk actions
- fix: the container app, app configuration and Azure Functions prefills, all labeled "Function name", now name what they are filled with ("Container app resource ID", "App configuration resource ID", "Function resource ID"); the Container Apps category is now called "Azure Container Apps"
- fix: sentence case for all user-visible labels, following the [wording guide](https://github.com/steadybit/extension-kit/blob/main/docs/wording.md)

### Dependency updates

- github.com/cenkalti/backoff/v7 v7.0.3 (added)
- github.com/ebitengine/purego v0.11.2 (added)
- github.com/elastic/go-sysinfo v1.15.5 → v1.16.0
- github.com/getkin/kin-openapi v0.153.0 → v0.154.0
- github.com/grpc-ecosystem/grpc-gateway/v2 v2.31.0 → v2.34.0
- github.com/steadybit/action-kit/go/action_kit_sdk v1.4.3 → v1.4.4
- github.com/steadybit/discovery-kit/go/discovery_kit_sdk v1.6.0 → v1.6.1
- github.com/steadybit/extension-kit v1.13.2 → v1.13.4
- go.opentelemetry.io/auto/sdk v1.2.1 → v1.2.2
- go.opentelemetry.io/otel/* v1.47.0 → v1.48.0 (7 modules)
- golang.org/x/crypto v0.58.0 → v0.59.0
- golang.org/x/exp v0.0.0-20260908205506-85c1c2202aba → v0.0.0-20261113113407-e3970619a1a4
- golang.org/x/net v0.62.0 → v0.63.0
- golang.org/x/term v0.47.0 → v0.48.0
- google.golang.org/genproto/* v0.0.0-20260928230214-8a89bd6388cc → v0.0.0-20261202194610-22e8acf14972 (2 modules)
- google.golang.org/grpc v1.84.0 → v1.85.0

## v1.3.21

- chore(deps): bump alpine from 3.24 to 3.25
- chore(deps): bump extension-kit to v1.13.1 and discovery-kit SDK to v1.5.1
- chore(deps): update action_kit_sdk to v1.4.3 and discovery_kit_sdk to v1.5.2
- chore(deps): update discovery_kit_sdk to v1.5.3
- chore(deps): update discovery_kit_sdk to v1.6.0
- chore: fail the App Configuration attack when a setting cannot be written
- chore: keep the Azure error when an NSG block rule fails
- chore: stop passing the unused token to ghcr-cleanup (#249)
- fix: the App Configuration attack reports an error when a setting can't be written
- fix: targets no longer disappear while the extension runs its first discovery after a restart. Until that discovery has finished, the extension tells the agent that it is not ready yet instead of reporting no targets, and the agent keeps the targets it already had. Needs [agent 2.5.1](https://changelog.steadybit.com/#agent-2.5.1) or later.

## v1.3.20

- chore(deps): bump github.com/KimMachineGun/automemlimit
- chore(deps): bump github.com/steadybit/extension-kit
- chore(deps): bump the steadybit group with 2 updates
- chore: remove invalid artifacthub.io/images annotation
- ci: CLA check with a GitHub App token (#240)
- ci: restart test environments without the deployer token (#246)
- ci: stop passing unused secrets to the shared workflow (#245)
- fix(ci): do not refresh the dev extension for runs from a fork (#243)

## v1.3.19

- chore(deps): bump github.com/steadybit/discovery-kit/go/discovery_kit_sdk
- fix(chart): raise default memory to 48Mi request / 128Mi limit (#238)
- fix(chart): raise default memory to 48Mi request / 128Mi limit (was 16Mi / 32Mi), to avoid OOM kills during discovery

## v1.3.18

- chore(deps): bump github.com/Azure/azure-sdk-for-go/sdk/azcore
- chore(deps): bump github.com/steadybit/action-kit/go/action_kit_api/v2

## v1.3.17

- chore(deps): bump github.com/KimMachineGun/automemlimit
- chore(deps): bump github.com/steadybit/action-kit/go/action_kit_test
- chore(deps): bump github.com/steadybit/extension-kit

## v1.3.16

- build(docker): build with golang:1.27-alpine to pick up Go patch releases
- chore(deps): bump github.com/Azure/azure-sdk-for-go/sdk/azidentity

## v1.3.15

- chore(deps): bump github.com/Azure/azure-sdk-for-go/sdk/azcore
- chore(deps): bump goreleaser/goreleaser from v2.18.1 to v2.18.3

## v1.3.14

- chore(deps): bump github.com/Azure/azure-sdk-for-go/sdk/azcore
- chore(deps): bump golang.org/x/net to v0.61.0
- chore(deps): update go toolchain to 1.27.2
- fix: retry hung ARM attempts in Service Bus disable attacks (#227)

## v1.3.13

- chore(deps): bump github.com/steadybit/action-kit/go/action_kit_test

## v1.3.12

- Add OpenTelemetry tracing support
- Update dependencies

## v1.3.11

- chore(deps): bump github.com/KimMachineGun/automemlimit from 0.7.5 to 1.0.0
- chore(deps): bump goreleaser/goreleaser from v2.18.0 to v2.18.1

## v1.3.10

- chore(deps): bump github.com/Azure/azure-sdk-for-go/sdk/azidentity
- chore(deps): bump github.com/steadybit/action-kit/go/action_kit_test
- chore(deps): bump goreleaser/goreleaser from v2.17.1 to v2.18.0

## v1.3.9

- chore(deps): bump github.com/steadybit/action-kit/go/action_kit_test
- chore(deps): bump github.com/steadybit/discovery-kit/go/discovery_kit_test
- chore(deps): bump github.com/stretchr/testify from 1.12.0 to 1.12.1

## v1.3.8

- chore(deps): bump github.com/stretchr/testify from 1.11.1 to 1.12.0
- chore(deps): bump steadybit kits and drop Go patch pin (#212)
- chore(deps): pin goreleaser build toolchain to go1.26.6
- chore(deps): use go-version-file, drop patch pin (go 1.26) (#211)

## v1.3.7

- chore(deps): bump goreleaser/goreleaser from v2.17.0 to v2.17.1
- feat: support filtering targets out of discovery
- fix: add missing label for azure.zone attribute

## v1.3.6

- chore(deps): update dependencies

## v1.3.5

- ci: skip build on .trivyignore.yml-only changes [skip ci]

## v1.3.4

- chore(deps): bump go to 1.26.5 (#207)
- chore(deps): bump go-openapi/swag/loading to fix go mod tidy (#209)
- refactor: register extension index via exthttp.RegisterRevisionedHandler (#208)

## v1.3.3

- chore(deps): bump github.com/Azure/azure-sdk-for-go/sdk/azidentity
- chore(deps): bump github.com/steadybit/extension-kit
- chore(deps): bump goreleaser/goreleaser from v2.16.0 to v2.17.0
- chore(deps): update dependencies
- chore: add Claude Code workflows (#204)
- chore: silence SonarQube finding on secrets: inherit in Claude workflows
- fix: close the timeout-orphan window in the NSG block-traffic attack
- fix: don't panic in the NSG block-traffic attack when the security-rule creation poll fails (the rule name was dereferenced before the error was checked), and record the created rule (under its deterministic name, before waiting for the operation) so it is cleaned up even if the create times out after the rule was already applied; cleanup now tolerates an already-removed rule
- fix: prevent panic and orphaned rules in NSG block-traffic attack
- fix: return a clear error instead of panicking when the block-traffic 'hosts' configuration is missing or not a list

## v1.3.2

- chore(deps): bump alpine from 3.23 to 3.24

## v1.3.1

- feat: add weekly auto patch-release workflow

## v1.2.9

- Support discovery group attribute via `STEADYBIT_EXTENSION_DISCOVERY_GROUP` env var (or `discovery.group` Helm value) — when set, the extension adds `steadybit.group=<value>` to every discovered target
- Update dependencies

## v1.2.8

- Bump Go to 1.26.3
- Update dependencies

## v1.2.7

- Bump Go to 1.26.2
- Update dependencies

## v1.2.6

- Bump Go to 1.25.9
- Support if-none-match for the extension list endpoint
- Make discoveries resilient to per-resource permission errors
- Update dependencies

## v1.2.5

- feat(chart): split image.name into image.registry + image.name
- Support global.priorityClassName
- Update alpine packages in Docker image to address CVEs
- Update dependencies

## v1.2.4

- Update dependencies

## v1.2.3

- Update dependencies

## v1.2.2

- Update dependencies

## v1.2.1

- Update dependencies

## v1.2.0
- (Beta) add support for Azure Function
- (Beta) add support for Network Security Groupy
- (Beta) add support for .Net container apps

## v1.0.17

- Updated dependencies (go 1.24)

## v1.0.16

- update dependencies

## v1.0.15

- extend enrichment to more kubernetes types
- update dependencies
- Use uid instead of name for user statement in Dockerfile

## v1.0.14

- Set new `Technology` property in extension description
- Update dependencies (go 1.23)

## v1.0.14

- Set new `Technology` property in extension description
- Update dependencies (go 1.23)

## v1.0.13

- fix: target enrichment rules from scale-set to node is incorrect

## v1.0.12

- Update dependencies (go 1.22)

## v1.0.11

- Update dependencies

## v1.0.10

- Update dependencies

## v1.0.9

- Update dependencies

## v1.0.8

- Update dependencies
- fixed enrichment for jvm instances

## v1.0.7

- fix for azure zone
- Update dependencies
- fix enrichments for kubernetes entities

## v1.0.6

- Added linux package

## v1.0.5

- refactored to use discovery-kit-sdk
- Update dependencies

## v1.0.4

- Added `pprof` endpoints for debugging purposes
- Update dependencies
- Enrichment for kubernetes entities

## v1.0.3
-
- Possibility to exclude attributes from discovery

## v1.0.2

 - Add functionality to discover and attack scale set instances / virtual machines

## v1.0.1

 - Remove Start function

## v1.0.0

 - Initial release
