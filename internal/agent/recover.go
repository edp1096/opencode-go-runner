package agent

import (
	"encoding/json"

	"opencode-go-runner/internal/provider"
	"opencode-go-runner/internal/recovery"
)

func recoveryMessage(role, content string) json.RawMessage {
	msg, _ := json.Marshal(provider.Message{
		Role:    role,
		Content: content,
	})
	return json.RawMessage(msg)
}

func recoverLength(st *agentState, reply agentReply) {
	if reply.TruncatedTools {
		st.Partial = ""
		st.History = append(st.History, recoveryMessage("user", recovery.SplitPrompt))
		return
	}
	if reply.Text == "" {
		st.History = append(st.History, recoveryMessage("user", recovery.RetryPrompt))
		return
	}

	st.Partial = recovery.Join(st.Partial, reply.Text)
	st.History = append(st.History,
		recoveryMessage("assistant", reply.Text),
		recoveryMessage("user", recovery.ContinuePrompt),
	)
}

func finishText(st *agentState, reply *agentReply) {
	// st.History already has partial assistant messages, so keep reply.Message as the final fragment and only merge partial text into reply.Text.
	if st.Partial != "" {
		reply.Text = recovery.Join(st.Partial, reply.Text)
	}
	st.Partial = ""
}
