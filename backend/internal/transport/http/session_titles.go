package httptransport

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// attachSessionTitles projects first-prompt titles onto a session page. Title
// lookup is best effort: a failed projection leaves titles empty instead of
// failing the listing, and it follows the event retention window because
// nothing is written back to agent_sessions.
func (s *server) attachSessionTitles(ctx context.Context, orgID string, sessions []runtime.Session) []runtime.Session {
	if len(sessions) == 0 {
		return sessions
	}
	ids := make([]string, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.ID)
	}
	titles, err := s.runtime.SessionTitles(ctx, orgID, ids)
	if err != nil {
		if s.logger != nil {
			s.logger.WarnContext(ctx, "project session titles failed", "organization_id", orgID, "error", err)
		}
		return sessions
	}
	for i := range sessions {
		if title, ok := titles[sessions[i].ID]; ok {
			sessions[i].Title = title.Text
			at := title.PromptAt
			sessions[i].FirstPromptAt = &at
		}
	}
	return sessions
}

// attachSessionTreeTitles applies the same projection to every session in the
// terminal -> user -> agent instance tree.
func (s *server) attachSessionTreeTitles(ctx context.Context, orgID string, tree runtime.SessionTree) runtime.SessionTree {
	var ids []string
	for _, endpoint := range tree.Endpoints {
		for _, user := range endpoint.Users {
			for _, agent := range user.Agents {
				for _, session := range agent.Sessions {
					ids = append(ids, session.ID)
				}
			}
		}
	}
	if len(ids) == 0 {
		return tree
	}
	titles, err := s.runtime.SessionTitles(ctx, orgID, ids)
	if err != nil {
		if s.logger != nil {
			s.logger.WarnContext(ctx, "project session tree titles failed", "organization_id", orgID, "error", err)
		}
		return tree
	}
	for e := range tree.Endpoints {
		for u := range tree.Endpoints[e].Users {
			for a := range tree.Endpoints[e].Users[u].Agents {
				sessions := tree.Endpoints[e].Users[u].Agents[a].Sessions
				for i := range sessions {
					if title, ok := titles[sessions[i].ID]; ok {
						sessions[i].Title = title.Text
						at := title.PromptAt
						sessions[i].FirstPromptAt = &at
					}
				}
			}
		}
	}
	return tree
}
