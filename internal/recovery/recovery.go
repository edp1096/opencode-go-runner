package recovery

import "strings"

const (
	ContinuePrompt = "Continue the interrupted response. Output only the missing suffix exactly, without repeating any existing prefix or adding commentary."
	SplitPrompt    = "The previous tool call was too large. Regenerate it as smaller calls without replaying completed actions; prefer a targeted edit_file call."
	RetryPrompt    = "The previous response was empty because it reached the output length limit. Reply again with a smaller, complete output."
)

func Join(partial, next string) string {
	if partial == "" {
		return next
	}
	if next == "" {
		return partial
	}
	if strings.HasPrefix(next, partial) {
		return next
	}
	return partial + next
}

func Add(a, b int) int {
	maxInt := int(^uint(0) >> 1)
	minInt := -maxInt - 1
	if b > 0 && a > maxInt-b {
		return maxInt
	}
	if b < 0 && a < minInt-b {
		return minInt
	}
	return a + b
}

func Usage(total, requestBytes, replyBytes int) int {
	if total > 0 {
		return total
	}
	combined := Add(requestBytes, replyBytes)
	if combined <= 0 {
		return 1
	}
	units := combined / 3
	if combined%3 != 0 {
		units++
	}
	return units
}
