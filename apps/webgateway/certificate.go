package main

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"log"
	"sync"
	"time"
)

const certificateCheck = time.Minute

// certificateFiles gives new connections the certificate that is in the files
// now, so a renewed one works without a restart. While the files cannot be
// read or do not match, as in the middle of a renewal, the last good one stays.
type certificateFiles struct {
	certificate, key string

	mu      sync.Mutex
	current *tls.Certificate
	checked time.Time
	failed  bool
}

func loadCertificate(certificate, key string) (*certificateFiles, error) {
	loaded, err := tls.LoadX509KeyPair(certificate, key)
	if err != nil {
		return nil, fmt.Errorf("load gateway HTTPS certificate: %w", err)
	}
	return &certificateFiles{certificate: certificate, key: key, current: &loaded, checked: time.Now()}, nil
}

func (c *certificateFiles) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.checked) < certificateCheck {
		return c.current, nil
	}
	c.checked = time.Now()
	loaded, err := tls.LoadX509KeyPair(c.certificate, c.key)
	if err != nil {
		if !c.failed {
			log.Printf("web gateway: keep the previous HTTPS certificate: %v", err)
		}
		c.failed = true
		return c.current, nil
	}
	c.failed = false
	if !bytes.Equal(loaded.Certificate[0], c.current.Certificate[0]) {
		log.Printf("web gateway: new HTTPS certificate, valid until %s", loaded.Leaf.NotAfter.Format(time.DateOnly))
		c.current = &loaded
	}
	return c.current, nil
}
