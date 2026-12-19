package main

// Backend routes are independent of the MCP tool names.
const (
	identityPath = "/api/v1/mcp/identity"
	healthPath   = "/api/v1/mcp/health"
	deliveryPath = "/api/v1/mcp/delivery-status"
	metricsPath  = "/api/v1/mcp/metrics"
	alertsPath   = "/api/v1/mcp/alerts"
)

var scopesByPath = map[string]string{
	identityPath: "romimail.identity",
	healthPath:   "romimail.health",
	deliveryPath: "romimail.delivery",
	metricsPath:  "romimail.metrics",
	alertsPath:   "romimail.alerts",
}
