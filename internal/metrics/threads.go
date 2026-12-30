package metrics

type Thread struct {
	TID        int32   `json:"tid"`
	Name       string  `json:"name"`
	CPUPercent float64 `json:"cpu_percent"`
	LastCPU    int     `json:"last_cpu"`
	CoreType   string  `json:"core_type"`
}

type ProcessThreads struct {
	Total   int      `json:"total"`
	Threads []Thread `json:"threads"`
}
