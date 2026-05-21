package motion

// MotionEventCallback is called when a timeline event fires during motion playback.
// eventName identifies the event (e.g., "play_sound", "switch_expression").
// payload carries optional event data.
type MotionEventCallback func(eventName string, payload any)

// TimelineEvent represents an event that fires at a specific time during motion playback.
type TimelineEvent struct {
	Time    float64 // seconds from motion start
	Name    string  // event identifier
	Payload any     // optional event data
}

// MotionWithEvents extends Motion with timeline-triggered event support.
type MotionWithEvents struct {
	Motion
	Events    []TimelineEvent
	firedMask []bool    // tracks which events have already fired
	callback  MotionEventCallback
}

// NewMotionWithEvents wraps a Motion with timeline events.
func NewMotionWithEvents(mtn Motion, events []TimelineEvent, callback MotionEventCallback) *MotionWithEvents {
	return &MotionWithEvents{
		Motion:    mtn,
		Events:    events,
		firedMask: make([]bool, len(events)),
		callback:  callback,
	}
}

// CheckEvents fires any timeline events whose time has been reached but not yet fired.
// localTime is the current playback position within the motion.
func (m *MotionWithEvents) CheckEvents(localTime float64) {
	if m.callback == nil {
		return
	}
	for i, e := range m.Events {
		if !m.firedMask[i] && localTime >= e.Time {
			m.firedMask[i] = true
			m.callback(e.Name, e.Payload)
		}
	}
}

// ResetFired resets all event fired flags (for looping motions).
func (m *MotionWithEvents) ResetFired() {
	m.firedMask = make([]bool, len(m.Events))
}
