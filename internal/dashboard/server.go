// Package dashboard provides the ANSI terminal HUD for Swarm telemetry.
package dashboard

import (
	"context"
	"errors"
	"net/http"

	"github.com/ngdtin979/ngdtin979agent/internal/swarm"
)

// Server is retained as a compatibility type; runtime is CLI-only.
type Server struct{}

func NewServer(_ *swarm.Engine) *Server { return &Server{} }
func (s *Server) Start() (string, error) {
	return "", errors.New("web dashboard disabled: CLI-only mode")
}
func (s *Server) Stop(context.Context) {}
func IsErrClosed(err error) bool       { return errors.Is(err, http.ErrServerClosed) }
