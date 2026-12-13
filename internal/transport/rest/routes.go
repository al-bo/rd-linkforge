package rest

const (
	routeHealthz   = "/healthz"
	routeReadyz    = "/readyz"
	routeOpenApi   = "/openapi.yaml"
	routeRegister  = "/auth/register"
	routeLogin     = "/auth/login"
	routeLinks     = "/links"
	routeLink      = "/links/{code}"
	routeLinkStats = routeLink + "/stats"
	routeTopStats  = "/stats/top"
)
