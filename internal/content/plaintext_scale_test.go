package content

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	scaleTableHeader          = "| Name | Value |\n|---|---|\n"
	scaleTableHeaderProjected = "Name · Value"
	scaleRowSeparator         = " / "
)

func scaleTableRow(i int) string {
	return fmt.Sprintf("| r%05d AT&amp;T \\*x\\* **b** | val%05d |\n", i, i)
}

func scaleTableRowProjected(i int) string {
	return fmt.Sprintf("r%05d AT&T *x* b · val%05d", i, i)
}

func scaleTable(rows int) string {
	var markdown strings.Builder
	markdown.WriteString(scaleTableHeader)
	for i := range rows {
		markdown.WriteString(scaleTableRow(i))
	}
	return markdown.String()
}

func TestProjectPlainText_ProjectsALargeTable(t *testing.T) {
	const rows = 2000
	projection := ProjectPlainText(scaleTable(rows))

	var wantText strings.Builder
	wantText.WriteString(scaleTableHeaderProjected)
	for i := range rows {
		wantText.WriteString(scaleRowSeparator + scaleTableRowProjected(i))
	}
	require.Equal(t, wantText.String(), projection.Text)

}
