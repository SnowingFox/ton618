package sandbox

import "time"

// ReadGateNow makes the next question read the file again.
func (s *Service) ReadGateNow() {
	s.gate.mu.Lock()
	s.gate.next = time.Time{}
	s.gate.mu.Unlock()
}
