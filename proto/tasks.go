package proto

// TaskList est l'état courant de la liste de tâches que tient l'agent. Elle
// remplace en entier la précédente ; une liste vide dit qu'il n'en reste
// aucune.
type TaskList struct {
	Items []Task `json:"items"`
}

// Task est une tâche de l'agent.
type Task struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Status vaut "pending", "in_progress" ou "completed".
	Status string `json:"status"`
	// Activity dit ce que l'agent fait, pour une tâche en cours.
	Activity string `json:"activity,omitempty"`
	// DependsOn sont les identifiants des tâches à finir avant celle-ci.
	DependsOn []string `json:"depends_on,omitempty"`
}

// États d'une tâche.
const (
	TaskPending    = "pending"
	TaskInProgress = "in_progress"
	TaskCompleted  = "completed"
)
