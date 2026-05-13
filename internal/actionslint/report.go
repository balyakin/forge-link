package actionslint

type Report struct {
	Workflows []WorkflowReport `json:"workflows"`
}

type WorkflowReport struct {
	Path        string    `json:"path"`
	Status      string    `json:"status"`
	Warnings    []Finding `json:"warnings,omitempty"`
	Blockers    []Finding `json:"blockers,omitempty"`
	Suggestions []string  `json:"suggestions,omitempty"`
}

type Finding struct {
	Severity string `json:"severity"`
	Message  string `json:"message"`
}
