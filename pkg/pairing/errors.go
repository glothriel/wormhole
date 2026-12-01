package pairing

import "fmt"

// ClientError is an error that indicate, that it's something wrong with the client
type ClientError struct {
	Err error
}

func (e ClientError) Error() string {
	return e.Err.Error()
}

// NewClientError creates a new PairingRequestClientError instance
func NewClientError(err error) ClientError {
	return ClientError{Err: err}
}

// ServerError is an error that indicate, that client request was OK, but server failed
type ServerError struct {
	Err error
}

func (e ServerError) Error() string {
	return e.Err.Error()
}

// NewServerError creates a new PairingRequestServerError instance
func NewServerError(err error) ServerError {
	return ServerError{Err: err}
}

// PeerKeyMismatchError is returned by the server when a pairing request uses the name of a known peer,
// but presents a different public key - usually because the client lost its storage and generated new keys.
type PeerKeyMismatchError struct {
	PeerName string
}

func (e PeerKeyMismatchError) Error() string {
	return fmt.Sprintf(
		"peer `%s` already exists on the server with a different public key; "+
			"if the client lost its keys, remove the stale peer on the server with "+
			"`wormhole peers delete %s` (or `DELETE /api/peers/v1/%s`) and the client will pair again",
		e.PeerName, e.PeerName, e.PeerName,
	)
}
