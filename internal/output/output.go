package output

import (
	"encoding/json"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/astrojose/workstream/internal/apperr"
)

type Envelope struct {
	OK      bool          `json:"ok"`
	Command string        `json:"command"`
	Data    any           `json:"data"`
	Error   *apperr.Error `json:"error"`
}

func JSON(out io.Writer, command string, data any, failure *apperr.Error) error {
	if failure != nil {
		data = nil
	}
	return json.NewEncoder(out).Encode(Envelope{OK: failure == nil, Command: command, Data: data, Error: failure})
}

func Table(rows [][]string) string {
	var buf strings.Builder
	table := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		_, _ = io.WriteString(table, strings.Join(row, "\t")+"\n")
	}
	_ = table.Flush()
	return buf.String()
}
