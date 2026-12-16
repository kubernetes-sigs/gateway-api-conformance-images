# epp-basic (Lightweight Endpoint Picker)

`epp-basic` is a minimal Endpoint Picker (EPP) stub built **strictly as conformance test infrastructure** for Gateway API `InferencePool` conformance tests.

> **Scope & Maintenance Policy:** This server is **not** a production or reference EPP implementation, and new feature requests are out of scope. It exists only to satisfy the Gateway API conformance test suite and should only change when conformance or `ext_proc` protocol requirements change. For production EPP implementations, see [llm-d](https://github.com/llm-d/llm-d-router).

## Provenance

- Migrated from `kubernetes-sigs/gateway-api-inference-extension` `main` at commit `f6274684049e1fdda587d8adfe6d7f07032c083e` (tracked in [kubernetes-sigs/gateway-api#4919](https://github.com/kubernetes-sigs/gateway-api/issues/4919)).
- Git history was not imported during the cross-repository migration; see [`cmd/lwepp`](https://github.com/kubernetes-sigs/gateway-api-inference-extension/tree/f6274684049e1fdda587d8adfe6d7f07032c083e/cmd/lwepp) and [`pkg/lwepp`](https://github.com/kubernetes-sigs/gateway-api-inference-extension/tree/f6274684049e1fdda587d8adfe6d7f07032c083e/pkg/lwepp) in `kubernetes-sigs/gateway-api-inference-extension` for historical commits.

## Core Functions

- **Envoy Integration**: Implements the Envoy External Processing (ext_proc) protocol to:
  - Receive request headers and set the target endpoint header to guide Envoy's routing decision.
  - Receive response headers and add a header indicating which endpoint served the request.
- **Simple Load Balancing**: Performs basic round-robin load balancing across available pods in the target pool.

## Configuration

`epp-basic` does not read `InferencePool` objects. The model server pods it picks from are set with flags:

- `--pod-namespace`: namespace of the model server pods.
- `--pod-selector`: labels that select them, as comma-separated `key=value` pairs.
- `--target-ports`: ports they serve on, as a comma-separated list.

## Conformance Testing Support

`epp-basic` includes two behaviors specifically to support the `InferencePool` conformance test suite.

### Header-Based Endpoint Filtering

Conformance tests need to steer individual requests to a specific backend pod in order to verify that routing works correctly. When the `test-epp-endpoint-selection` request header is present, `epp-basic` restricts its candidate pool to only the pods whose IP addresses appear in the header (comma-separated). If none of the listed IPs match a known pod, `epp-basic` responds with HTTP 503. If the header is absent, it uses round-robin across all available pods.

> **Note**: This header is only intended for use in test environments. It should not be present in production traffic.

### Served Endpoint Reporting

The `GatewayDestinationEndpointServed` test sends a unique `x-conformance-request-id`
header. `epp-basic` logs the served endpoint from response metadata together with that ID
as a JSON `Conformance served endpoint observation` event. After validating the
client response and backend, the test polls EPP pod logs with a bounded timeout.
This permits the gateway to send the client response before EPP processes response
metadata; no response-header mutation is required for this test to pass.

The test runner needs access to list EPP pods and read their `pods/log` subresource.
The conformance manifests already configure `epp-basic` with the JSON log encoder.
Missing observations time out, while missing or incorrect metadata in a matching
observation fails the test. Unique request IDs prevent old or unrelated records
from satisfying it. Logs use normal container log retention, with no in-memory
observation store to clean up.

`epp-basic` retains `x-conformance-test-served-endpoint` response headers for existing
users and other tests; this test no longer uses them as its evidence.
