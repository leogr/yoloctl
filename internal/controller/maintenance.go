package controller

import "context"

// RunMaintenance admits only an idle controller with certain durable state.
// It participates in draining, yields to new mutations, and never blocks reads.
// Its callback may remove only disposable storage using a fresh inventory, or
// do work that is safe to cancel and repeat; user operations retain the normal
// receipt/recovery contract.
func (s *Server) RunMaintenance(ctx context.Context, run func(context.Context) error) (bool, error) {
	s.mu.Lock()
	if s.active != 0 || s.withholdsBackground() {
		s.mu.Unlock()
		return false, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	s.backgroundCancel = cancel
	s.active++
	s.idle = make(chan struct{})
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		s.backgroundCancel = nil
		s.active--
		if s.active == 0 {
			close(s.idle)
		}
		s.mu.Unlock()
	}()
	return true, run(ctx)
}

// RunObservation runs a background read beside any running operation. It is
// not counted as work: no mutation cancels it and no drain waits for it. It is
// withheld where RunMaintenance is, except for running work.
func (s *Server) RunObservation(ctx context.Context, run func(context.Context) error) error {
	s.mu.Lock()
	withheld := s.withholdsBackground()
	s.mu.Unlock()
	if withheld {
		return nil
	}
	return run(ctx)
}

// withholdsBackground is called with s.mu held.
func (s *Server) withholdsBackground() bool {
	return s.draining || s.RecoveryRequired || s.receiptFailure != nil || s.nativeStorageFailure != nil
}
