package metrics

const (
	HealthOK       = "ok"
	HealthWarning  = "warning"
	HealthCritical = "critical"
)

type Health struct {
	Checks   []HealthCheck `json:"checks"`
	Warnings int           `json:"warnings"`
	Critical int           `json:"critical"`
}

type HealthCheck struct {
	ID      string       `json:"id"`
	Title   string       `json:"title"`
	Status  string       `json:"status"`
	Summary string       `json:"summary"`
	Items   []HealthItem `json:"items"`
}

type HealthItem struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Target   string `json:"target"`
	Message  string `json:"message"`
	Link     string `json:"link,omitempty"`
	LinkText string `json:"link_text,omitempty"`
	Muted    bool   `json:"muted,omitempty"`
}

type ArrayState struct {
	State       string   `json:"state"`
	Disks       int      `json:"disks,omitempty"`
	Missing     int      `json:"missing,omitempty"`
	SyncAction  string   `json:"sync_action,omitempty"`
	SyncPercent *float64 `json:"sync_percent,omitempty"`
}
