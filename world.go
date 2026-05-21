package cubism

// World manages multiple Live2D models, centralizing their update lifecycle.
// This is the foundation for multi-character VTuber setups and scene management.
type World struct {
	models []*Model
}

// NewWorld creates a new empty World.
func NewWorld() *World {
	return &World{
		models: make([]*Model, 0),
	}
}

// Add adds a model to the world.
func (w *World) Add(m *Model) {
	w.models = append(w.models, m)
}

// Remove removes a model from the world by reference equality.
func (w *World) Remove(m *Model) {
	for i, existing := range w.models {
		if existing == m {
			w.models = append(w.models[:i], w.models[i+1:]...)
			return
		}
	}
}

// Len returns the number of models in the world.
func (w *World) Len() int {
	return len(w.models)
}

// Models returns the model slice for external iteration.
func (w *World) Models() []*Model {
	return w.models
}

// Update updates all models in the world with the given delta time.
func (w *World) Update(delta float64) {
	for _, m := range w.models {
		m.Update(delta)
	}
}
