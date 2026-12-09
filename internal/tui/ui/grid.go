package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Tone picks a theme colour for a grid cell.
type Tone int

const (
	ToneNormal Tone = iota
	ToneMuted
	ToneOK
	ToneWarn
	ToneError
)

// GridCol describes one grid column.
type GridCol struct {
	Title string
	Min   int  // narrowest width the column is squeezed to
	Max   int  // widest it grows to; 0 = as wide as its content
	Flex  int  // weight when sharing spare width; 0 = only as wide as needed
	Right bool // right-align the cells
}

// Grid is a scrollable table with a row cursor, an optional column cursor
// and horizontal scrolling when the columns do not fit.
type Grid struct {
	Cols []GridCol
	Rows [][]string
	// Cursor is the selected row; ColCursor the selected column (-1 = row selection only).
	Cursor, ColCursor int
	Offset, ColOffset int
	// Tone colours a cell of an unselected row; nil = no colours.
	Tone func(row, col int) Tone
}

// NewGrid creates a grid with row selection only.
func NewGrid(cols ...GridCol) *Grid { return &Grid{Cols: cols, ColCursor: -1} }

// SetRows replaces the rows and keeps the cursor in range.
func (g *Grid) SetRows(rows [][]string) {
	g.Rows = rows
	g.Cursor = max(0, min(g.Cursor, len(rows)-1))
}

// Move moves the row cursor by delta rows.
func (g *Grid) Move(delta int) { g.Cursor = max(0, min(len(g.Rows)-1, g.Cursor+delta)) }

// MoveCol moves the column cursor by delta columns.
func (g *Grid) MoveCol(delta int) {
	if g.ColCursor >= 0 {
		g.ColCursor = max(0, min(len(g.Cols)-1, g.ColCursor+delta))
	}
}

// natural returns the content width of column c, capped by its Max.
func (g *Grid) natural(c int) int {
	w := lipgloss.Width(g.Cols[c].Title)
	for _, r := range g.Rows {
		if c < len(r) {
			w = max(w, lipgloss.Width(SafeStyled(r[c])))
		}
	}
	if m := g.Cols[c].Max; m > 0 {
		w = min(w, m)
	}
	return max(w, g.Cols[c].Min, 1)
}

// layout picks the visible columns and their widths for the given width.
func (g *Grid) layout(width int) (first int, widths []int) {
	if len(g.Cols) == 0 {
		return 0, nil
	}
	if g.ColCursor >= 0 {
		g.ColOffset = min(g.ColOffset, g.ColCursor)
	}
	g.ColOffset = max(0, min(g.ColOffset, len(g.Cols)-1))
	for {
		used, n := 0, 0
		for c := g.ColOffset; c < len(g.Cols); c++ {
			w := g.natural(c)
			gap := 0
			if n > 0 {
				gap = 2
			}
			if n > 0 && used+gap+min(w, max(g.Cols[c].Min, 6)) > width {
				break
			}
			used += gap + w
			n++
		}
		if g.ColCursor >= g.ColOffset+n && g.ColOffset < g.ColCursor {
			g.ColOffset++
			continue
		}
		first = g.ColOffset
		widths = make([]int, n)
		for i := range widths {
			widths[i] = g.natural(first + i)
		}
		break
	}
	avail := width - 2*(len(widths)-1)
	sum := 0
	for _, w := range widths {
		sum += w
	}
	for sum > avail {
		pick := -1
		for i, w := range widths {
			c := g.Cols[first+i]
			if w > max(c.Min, 3) && (pick < 0 || (c.Flex > 0 && g.Cols[first+pick].Flex == 0) || (c.Flex > 0) == (g.Cols[first+pick].Flex > 0) && w > widths[pick]) {
				pick = i
			}
		}
		if pick < 0 {
			break
		}
		widths[pick]--
		sum--
	}
	if sum < avail {
		weight := 0
		for i := range widths {
			weight += g.Cols[first+i].Flex
		}
		if weight > 0 {
			spare := avail - sum
			for i := range widths {
				widths[i] += spare * g.Cols[first+i].Flex / weight
			}
		}
	}
	return first, widths
}

func (g *Grid) cell(s string, w int, right bool) string {
	s = Truncate(SafeStyled(strings.ReplaceAll(s, "\n", "⏎")), w)
	if right {
		if n := w - lipgloss.Width(s); n > 0 {
			return strings.Repeat(" ", n) + s
		}
		return s
	}
	return PadRight(s, w)
}

// View renders the header and as many rows as fit in height lines.
func (g *Grid) View(t *Theme, width, height int) []string {
	first, widths := g.layout(width)
	if len(widths) == 0 {
		return nil
	}
	head := make([]string, len(widths))
	for i, w := range widths {
		head[i] = g.cell(g.Cols[first+i].Title, w, g.Cols[first+i].Right)
	}
	lines := []string{t.Header.Render(strings.Join(head, "  "))}
	rowsH := max(1, height-1)
	g.Offset = KeepVisible(g.Offset, g.Cursor, rowsH)
	g.Offset = max(0, min(g.Offset, len(g.Rows)-rowsH))
	cursorCell := lipgloss.NewStyle().Reverse(true).Bold(true)
	for r := g.Offset; r < min(len(g.Rows), g.Offset+rowsH); r++ {
		cells := make([]string, len(widths))
		for i, w := range widths {
			c := first + i
			text := ""
			if c < len(g.Rows[r]) {
				text = g.Rows[r][c]
			}
			s := g.cell(text, w, g.Cols[c].Right)
			switch {
			case r == g.Cursor && c == g.ColCursor:
				s = cursorCell.Render(s)
			case r == g.Cursor:
				s = t.Selected.Render(s)
			case g.Tone != nil:
				s = tone(t, g.Tone(r, c)).Render(s)
			}
			cells[i] = s
		}
		sep := "  "
		if r == g.Cursor {
			sep = t.Selected.Render("  ")
		}
		lines = append(lines, strings.Join(cells, sep))
	}
	return lines
}

func tone(t *Theme, k Tone) lipgloss.Style {
	switch k {
	case ToneMuted:
		return t.Muted
	case ToneOK:
		return t.OK
	case ToneWarn:
		return t.Warn
	case ToneError:
		return t.Error
	}
	return lipgloss.NewStyle()
}

// ToneStyle returns the theme style for a tone.
func ToneStyle(t *Theme, k Tone) lipgloss.Style { return tone(t, k) }
