package motion

// TransitionRule defines a declarative rule for motion transitions.
// Rules are evaluated when a trigger event fires, and the highest-priority
// matching rule determines which motion to play next.
type TransitionRule struct {
	// From is the source motion group name, or "" for "any".
	From string
	// To is the target motion group name to play.
	To string
	// Trigger is the event name that activates this rule (e.g., "click", "voiceEnd").
	Trigger string
	// Priority determines which rule wins when multiple match.
	Priority int
	// Interruptible indicates whether the current motion can be interrupted.
	Interruptible bool
}

// TransitionTable is a collection of transition rules keyed by trigger name.
type TransitionTable struct {
	rules map[string][]TransitionRule
}

// NewTransitionTable creates a new empty transition table.
func NewTransitionTable() *TransitionTable {
	return &TransitionTable{
		rules: make(map[string][]TransitionRule),
	}
}

// AddRule registers a transition rule.
func (t *TransitionTable) AddRule(r TransitionRule) {
	t.rules[r.Trigger] = append(t.rules[r.Trigger], r)
}

// FindMatch finds the best-matching rule for a trigger and current motion group.
// Returns the target group name and true if a match is found.
func (t *TransitionTable) FindMatch(trigger, currentGroup string) (string, int, bool) {
	rules, ok := t.rules[trigger]
	if !ok {
		return "", 0, false
	}

	bestPriority := -1
	bestTarget := ""
	for _, r := range rules {
		// Check "from" wildcard or exact match
		if r.From != "" && r.From != currentGroup {
			continue
		}
		if r.Priority > bestPriority {
			bestPriority = r.Priority
			bestTarget = r.To
		}
	}
	return bestTarget, bestPriority, bestTarget != ""
}

// HandleTrigger evaluates rules for a trigger and starts the matched motion.
// Returns the motion ID, or -1 if no match was found or the motion was blocked.
func (mm *CubismMotionManager) HandleTrigger(trigger, currentGroup string, table *TransitionTable, getMotion func(group string, index int) (Motion, bool)) int {
	target, priority, ok := table.FindMatch(trigger, currentGroup)
	if !ok {
		return -1
	}
	mtn, found := getMotion(target, 0)
	if !found {
		return -1
	}
	return mm.StartMotionWithPriority(mtn, false, priority)
}
