package spool

// Sync makes a handoff from another durable source safe before deleting it.
// Periodic sync settings still apply to ordinary in-process observations.
func (s *FileSpool) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrQueueClosed
	}
	if s.active != nil {
		if err := s.active.sync(); err != nil {
			return err
		}
	}
	return s.saveMetaLocked(false)
}

func (s *Spool) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrQueueClosed
	}
	return nil
}
