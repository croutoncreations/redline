package primer

// SetAccounts replaces the accounts while the service runs. The maps must not
// be changed afterwards. A nil pinger keeps the current one.
func (s *Service) SetAccounts(providers, logins map[string]string, pinger Pinger) {
	s.accountsMu.Lock()
	s.Providers, s.Login = providers, logins
	if pinger != nil {
		s.Pinger = pinger
	}
	s.accountsMu.Unlock()
	// An account that comes back is treated as after a service start.
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.lastCheck {
		if _, ok := providers[id]; !ok {
			delete(s.lastCheck, id)
		}
	}
}

// Kind is the provider kind the primer uses for an account, or "".
func (s *Service) Kind(account string) string { return s.providers()[account] }

func (s *Service) providers() map[string]string {
	s.accountsMu.RLock()
	defer s.accountsMu.RUnlock()
	return s.Providers
}

func (s *Service) logins() map[string]string {
	s.accountsMu.RLock()
	defer s.accountsMu.RUnlock()
	return s.Login
}

func (s *Service) pinger() Pinger {
	s.accountsMu.RLock()
	defer s.accountsMu.RUnlock()
	return s.Pinger
}
