package rest

const (
	routeHealthz   = "/healthz"
	routeReadyz    = "/readyz"
	routeRedirect  = "/{code}"
	routeOpenAPI   = "/openapi.yaml"
	routeDocs      = "/docs/"
	routeApp       = "/app/"
	routeLive      = "/ws/live"
	routeRegister  = "/auth/register"
	routeLogin     = "/auth/login"
	routeLinks     = "/links"
	routeLink      = "/links/{code}"
	routeLinkStats = routeLink + "/stats"
	routeTopStats  = "/stats/top"
)
