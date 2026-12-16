//go:build !windows

package translate

import (
	"net/http"
	"time"
)

func googleHTTPClient() *http.Client {
	return SharedHTTPClient(8 * time.Second)
}
