# ext-authz-basic

`ext-authz-basic` is a stateless external authorization server built **only as conformance test infrastructure**, for example for Gateway API `HTTPExternalAuthFilter` tests and kube-agentic-networking `ExternalAuth` tests. It is not a production or reference authorization server.

It serves both Envoy external authorization protocols:

- gRPC: `envoy.service.auth.v3.Authorization/Check`. Request headers are read from `headers`, or from `header_map` when the gateway sets `encode_raw_headers`.
- HTTP: a `200` response allows the request, `403` denies it.

A request is allowed when its headers match one of the configured rules. Allowed requests get the `x-ext-authz-check: allowed` header, so tests can check that the gateway forwards headers set by the authorization server. Denied requests get no extra headers.

## Configuration

Environment variables:

- `ALLOW_RULES`: rules separated by `;`. A rule is one or more terms joined by `&`, and a term is `header=value[,value]`. A request is allowed if any rule matches, and a rule matches when all of its terms match. A term matches when the request has the header and each of its values is one of the listed values. Header names are case-insensitive and values are exact. Empty values are rejected. With no rules, every request is denied.
- `GRPC_PORT`: gRPC port, default `9001`.
- `HTTP_PORT`: HTTP port, default `9002`.

Examples:

```
# Allow requests that carry X-Allow: true.
ALLOW_RULES="X-Allow=true"

# Allow MCP initialize, and tools/call only for two tools.
ALLOW_RULES="Mcp-Method=initialize;Mcp-Method=tools/call&Mcp-Name=get-sum,get-env"
```

For the HTTP protocol, Envoy only forwards a few request headers to the authorization server by default. Add the headers your rules use to the gateway's list of allowed headers.
