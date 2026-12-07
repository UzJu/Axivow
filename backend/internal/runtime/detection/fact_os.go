package detection

import (
	"net"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// AxivowOSProbe carries OS-level process, socket and file observations. They
// are endpoint evidence, not product hook events. Without extraction the kind
// becomes unsupported_event_kind and suppresses the whole session's verdict;
// dropping them would hide real process and network evidence. The Agent hashes
// file paths and scrubs credential-like values before upload, so only the
// fields present in the envelope are used, with untrusted integrity.
func osProbeFact(sessionID string, event runtime.StoredEvent) ([]Fact, bool) {
	if !strings.EqualFold(strings.TrimSpace(event.NativeEventName), "AxivowOSProbe") {
		return nil, false
	}
	fields := normalizedFields(event)
	switch strings.ToLower(firstString(fields, "kind")) {
	case "process":
		command := firstString(fields, "cmdline")
		name := firstString(fields, "name", "executable")
		if command == "" && name == "" {
			return nil, true
		}
		fact := osProbeBase(sessionID, event, FactToolCall)
		fact.Tool.Name = firstNonEmpty(boundText(name, 256), "os-process")
		if command != "" {
			fact.Tool.Input["command"] = boundText(command, 1200)
		}
		if executable := firstString(fields, "executable"); executable != "" {
			fact.Tool.Input["executable"] = boundText(executable, 1024)
		}
		return []Fact{fact}, true
	case "socket":
		remote := firstString(fields, "remote_addr")
		local := firstString(fields, "local_addr")
		if remote == "" && local == "" {
			return nil, true
		}
		fact := osProbeBase(sessionID, event, FactNetwork)
		if remote != "" {
			fact.Tool.Input["remote_addr"] = boundText(remote, 256)
			if host := socketHost(remote); host != "" {
				fact.Network.Hosts = appendUniqueString(fact.Network.Hosts, host)
			}
		}
		if local != "" {
			fact.Tool.Input["local_addr"] = boundText(local, 256)
		}
		return []Fact{fact}, true
	case "file":
		operation := firstString(fields, "operation")
		pathHash := firstString(fields, "path_hash")
		if operation == "" && pathHash == "" {
			return nil, true
		}
		fact := osProbeBase(sessionID, event, FactFile)
		if operation != "" {
			fact.Tool.Input["operation"] = boundText(operation, 64)
		}
		if pathHash != "" {
			fact.Tool.Input["path_hash"] = boundText(pathHash, 128)
		}
		return []Fact{fact}, true
	default:
		// coverage-only probe records carry no process/socket/file evidence.
		return nil, true
	}
}

func osProbeBase(sessionID string, event runtime.StoredEvent, kind FactKind) Fact {
	return Fact{
		SchemaVersion: FactSchemaVersion,
		ID:            FactID(sessionID, event.EventID, kind),
		SessionID:     sessionID,
		Kind:          kind,
		Actor:         ActorSystem,
		Product:       event.AgentProduct,
		Surface:       event.Surface,
		Integrity:     IntegrityToolUntrusted,
		ObservedAt:    event.ObservedAt,
		RawEventID:    event.EventID,
		Tool:          ToolFact{Input: map[string]string{}},
		Coverage:      Coverage{State: CoverageComplete, Fields: map[string]string{}},
	}
}

// socketHost extracts the peer host from an address snapshot. Addresses the
// probe reports may omit the port; those are kept as-is after trimming.
func socketHost(address string) string {
	address = strings.TrimSpace(address)
	if address == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(address); err == nil {
		return strings.ToLower(host)
	}
	if strings.Count(address, ":") > 1 {
		return strings.ToLower(strings.Trim(address, "[]"))
	}
	return strings.ToLower(address)
}
