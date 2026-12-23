package uptime

// monitorStateTransitions defines the persisted monitor state graph. A first
// failed probe stays PENDING until its configured failure threshold is met.
var monitorStateTransitions = map[string]map[string]bool{
	"PENDING": {"PENDING": true, "UP": true, "DOWN": true},
	"UP":      {"UP": true, "DOWN": true, "PENDING": true},
	"DOWN":    {"DOWN": true, "UP": true, "PENDING": true},
}

func canTransitionMonitorState(from, to string) bool {
	return monitorStateTransitions[from][to]
}
