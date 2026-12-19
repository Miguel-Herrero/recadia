package a

import (
	"net/http"
	"time"
)

func bad() {
	_ = &http.Client{}                                // want `http.Client without Timeout`
	_ = http.Client{Transport: http.DefaultTransport} // want `http.Client without Timeout`
	_ = new(http.Client)                              // want `new\(http.Client\) has no Timeout`
	_ = http.DefaultClient                            // want `http.DefaultClient has no Timeout`
	_, _ = http.Get("http://example.com")             // want `http.Get uses http.DefaultClient`
	_, _ = http.Post("http://example.com", "", nil)   // want `http.Post uses http.DefaultClient`
}

func good() {
	c := &http.Client{Timeout: 2 * time.Second}
	_, _ = c.Get("http://example.com")
	_ = http.Client{Timeout: time.Second}
}
