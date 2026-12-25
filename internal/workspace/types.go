package workspace

import "os"

type Access struct {
	Read     []string
	Write    []string
	Commands map[string][]string
}

type Env struct {
	Root     *os.Root
	Spec     Access
	Versions map[string]string
}

type Call struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}
