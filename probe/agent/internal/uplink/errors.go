package uplink

import "errors"

var (
	ErrAlreadyConnected = errors.New("uplink already connected")
	ErrNotConnected     = errors.New("uplink not connected")
	ErrMissingConfig    = errors.New("server_url and api_key are required")
)
