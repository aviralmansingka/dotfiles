package bus

type DispatchJob struct {
	ID      int64  `json:"id"`
	Actor   string `json:"actor"`
	Thread  int64  `json:"thread"`
	Message int64  `json:"message"`
	State   string `json:"state"`
	Tries   int    `json:"tries"`
	Error   string `json:"error,omitempty"`
}

type DispatchSession struct {
	Actor       string `json:"actor"`
	Thread      int64  `json:"thread"`
	Harness     string `json:"harness"`
	Session     string `json:"session"`
	LastMessage int64  `json:"last_message"`
	State       string `json:"state,omitempty"`
}
