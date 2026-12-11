# ext-authz-basic

`ext-authz-basic` is a stateless external authorization server built **only as conformance test infrastructure**. It is not a production or reference authorization server.

It serves both Envoy external authorization protocols:

- gRPC: `envoy.service.auth.v3.Authorization/Check`
- HTTP: a `200` response allows the request, `403` denies it

A request is allowed when one of its headers matches one of the configured rules. Allowed requests get the `x-ext-authz-check: allowed` header, so tests can check that the gateway forwards headers set by the authorization server.

## Configuration

Environment variables:

- `ALLOW_RULES`: rules separated by `;`, each `header=value[,value]`. A request is allowed if any rule matches. Header names are case-insensitive, values are exact. With no rules, every request is denied.
- `GRPC_PORT`: gRPC port, default `9001`.
- `HTTP_PORT`: HTTP port, default `9002`.

Example, which allows MCP `initialize` and calls to two tools:

```
ALLOW_RULES="Mcp-Method=initialize;Mcp-Name=get-sum,get-env"
```

For the HTTP protocol, Envoy only forwards a few request headers to the authorization server by default. Add the headers your rules use to the gateway's list of allowed headers.
