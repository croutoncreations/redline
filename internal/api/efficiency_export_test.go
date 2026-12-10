package api

// CountCapacityEstimates calls observe each time the efficiency report
// computes a fresh capacity calibration (not when it reuses the cache).
func CountCapacityEstimates(s *Server, observe func()) {
	s.efficiencyCapacity.observe = observe
}
