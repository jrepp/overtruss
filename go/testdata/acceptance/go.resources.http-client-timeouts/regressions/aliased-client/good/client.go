// Package client keeps request deadlines through HTTP client aliases.
package client

import (
	"net/http"
	"time"
)

type BrokerClient = http.Client

// Bounded sets the deadline on the real HTTP client.
func Bounded() *BrokerClient { return &BrokerClient{Timeout: time.Second} }

// Configured uses a positive constant through the alias.
func Configured() *BrokerClient { return &BrokerClient{Timeout: time.Duration(15) * time.Second} }
