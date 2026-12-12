package runtime

// EndpointOwner is the organization-recorded owner of an endpoint, projected
// into detection read models. It is organization metadata, never an Axivow
// login; nil means no owner has been registered for the endpoint.
type EndpointOwner struct {
	Name    string `json:"name"`
	Account string `json:"account"`
}

// NewEndpointOwner returns nil when no owner is registered so JSON carries
// null instead of an empty object. A non-empty account without a name is
// still projected: it is the operator's only attribution evidence.
func NewEndpointOwner(name, account string) *EndpointOwner {
	if name == "" && account == "" {
		return nil
	}
	return &EndpointOwner{Name: name, Account: account}
}
