// Package client shows that a type alias does not add a timeout.
package client

import (
	"net/http"
	"time"
)

type BrokerClient = http.Client

// Bare omits the deadline through an alias of the real HTTP client.
func Bare() *BrokerClient { return &BrokerClient{} }

// Disabled explicitly sets a non-positive deadline through the alias.
func Disabled() *BrokerClient { return &BrokerClient{Timeout: time.Duration(0)} }
