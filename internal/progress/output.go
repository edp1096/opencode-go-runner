package progress

func (r *Run) Emit(id, state string) {
	r.write(id, state, nil)
}

func (r *Run) Finish(id, state string, result any) {
	r.write(id, state, result)
}

func (r *Run) Err() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

func (r *Run) write(id, state string, result any) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.enc == nil || r.err != nil {
		return
	}
	event := struct {
		ID     string `json:"id"`
		State  string `json:"state"`
		Result any    `json:"result,omitempty"`
	}{
		ID:     id,
		State:  state,
		Result: result,
	}
	if err := r.enc.Encode(event); err != nil {
		r.err = err
		if r.cancel != nil {
			r.cancel()
		}
	}
}
