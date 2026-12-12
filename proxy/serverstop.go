package proxy

import (
	"context"
	"net/http"
	"time"
)

// StopServer stops taking connections and gives open requests, exit streams included, up to wait
// to end; what is still open then is closed, and the deadline error is returned.
func StopServer(server *http.Server, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	err := server.Shutdown(ctx)
	if err != nil {
		server.Close()
	}
	return err
}
