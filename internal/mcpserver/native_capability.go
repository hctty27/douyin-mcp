package mcpserver

import "encoding/json"

// supportsNativeForm checks capability declarations on each MRTR request.
// A declaration is not an authenticated identity. The independent host
// verifier must succeed before a caller is admitted to the write path.
func supportsNativeForm(raw []byte) bool {
	var request struct {
		Params struct {
			Meta struct {
				Version      string `json:"io.modelcontextprotocol/protocolVersion"`
				Capabilities struct {
					Elicitation struct {
						Form *map[string]any `json:"form"`
					} `json:"elicitation"`
				} `json:"io.modelcontextprotocol/clientCapabilities"`
			} `json:"_meta"`
		} `json:"params"`
	}
	return json.Unmarshal(raw, &request) == nil &&
		request.Params.Meta.Version == "2026-07-28" &&
		request.Params.Meta.Capabilities.Elicitation.Form != nil
}
