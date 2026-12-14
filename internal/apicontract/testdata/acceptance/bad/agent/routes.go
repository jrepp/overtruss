package agent

type router interface {
	Group(prefix string) router
	GET(path string, handler any)
	POST(path string, handler any)
}

func registerRoutes(r router) {
	api := r.Group("/api")
	api.GET("/sessions", nil)
	api.GET("/sessions/:id", nil)
	api.POST("/debug/replay", nil)
	api.POST("/internal/shadow", nil)
}
