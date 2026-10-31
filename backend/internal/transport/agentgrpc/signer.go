package agentgrpc

// PolicySigner signs a policy snapshot payload so agents can verify it.
type PolicySigner interface {
	Sign(data []byte) []byte
	PublicKeyPEM() []byte
}
