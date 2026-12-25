package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sort"
	"text/tabwriter"
	"time"

	"opencode-go-runner/internal/config"
)

const modelsURL = "https://opencode.ai/inference/go/v1/models"

func ShowModels(provider string) error {
	url := modelsURL
	if provider == config.CommandCode {
		url = "https://api.commandcode.ai/provider/v1/models"
	}
	return listModels(os.Stdout, url, provider)
}

// The public catalog needs neither a local configuration nor credentials.
func listModels(out io.Writer, url, provider string) error {
	client := http.Client{Timeout: 20 * time.Second}
	res, err := client.Get(url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s model catalog HTTP %d", provider, res.StatusCode)
	}
	var catalog struct {
		Data []struct {
			ID, Name, Type string
			Endpoints      []string `json:"supported_endpoints"`
		}
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&catalog); err != nil {
		return err
	}
	sort.Slice(catalog.Data, func(i, j int) bool { return catalog.Data[i].ID < catalog.Data[j].ID })
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "MODEL ID (config.ini)\tNAME")
	count := 0
	for _, m := range catalog.Data {
		compatible := m.Type == "chat"
		if provider == config.CommandCode {
			compatible = slices.Contains(m.Endpoints, "/chat/completions")
		}
		if !compatible || m.ID == "" {
			continue
		}
		fmt.Fprintf(w, "%s\t%s\n", m.ID, m.Name)
		count++
	}
	if count == 0 {
		return errors.New("no compatible chat models in catalog")
	}
	return w.Flush()
}
