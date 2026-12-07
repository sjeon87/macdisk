package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jeon/macdisk/internal/format"
	"github.com/jeon/macdisk/internal/fsutil"
)

// DeleteTarget describes one item queued for deletion in ConfirmModal.
type DeleteTarget struct {
	Path  string
	Label string
	Bytes int64
	Meta  any
}

// ConfirmModal renders a Trash or permanent delete confirmation dialog.
type ConfirmModal struct {
	Active        bool
	Mode          fsutil.DeleteMode
	ActionTag     string
	Title         string
	Warning       string
	CustomWarning bool
	Items         []DeleteTarget
	TotalBytes    int64
	Input         textinput.Model
	ErrMsg        string
}

// NewConfirmModal initializes a reusable confirmation modal.
func NewConfirmModal() ConfirmModal {
	ti := textinput.New()
	ti.Placeholder = "DELETE"
	ti.CharLimit = 12
	ti.Width = 24
	return ConfirmModal{Input: ti}
}

// OpenTrash opens a Move to Trash confirmation dialog.
func (m *ConfirmModal) OpenTrash(actionTag, title string, items []DeleteTarget) {
	m.OpenTrashWithWarning(actionTag, title, "", items)
}

// OpenTrashWithWarning opens a Move to Trash confirmation dialog with an optional custom warning.
func (m *ConfirmModal) OpenTrashWithWarning(actionTag, title, warning string, items []DeleteTarget) {
	m.Active = true
	m.Mode = fsutil.ModeTrash
	m.ActionTag = actionTag
	m.Title = title
	if strings.TrimSpace(warning) != "" {
		m.Warning = warning
		m.CustomWarning = true
	} else {
		m.Warning = "Items move to the macOS Trash folder."
		m.CustomWarning = false
	}
	m.Items = items
	m.TotalBytes = sumTargets(items)
	m.ErrMsg = ""
	m.Input.Blur()
	m.Input.SetValue("")
}

// OpenPermanent opens a permanent delete confirmation dialog gated by typing DELETE.
func (m *ConfirmModal) OpenPermanent(actionTag, title, warning string, items []DeleteTarget) {
	m.Active = true
	m.Mode = fsutil.ModePermanent
	m.ActionTag = actionTag
	m.Title = title
	if warning == "" {
		warning = "Permanent delete cannot restore files."
	}
	m.Warning = warning
	m.CustomWarning = false
	m.Items = items
	m.TotalBytes = sumTargets(items)
	m.ErrMsg = ""
	m.Input.SetValue("")
	m.Input.Focus()
}

// Close hides the modal and clears state.
func (m *ConfirmModal) Close() {
	m.Active = false
	m.CustomWarning = false
	m.Items = nil
	m.ErrMsg = ""
	m.Input.Blur()
	m.Input.SetValue("")
}

// Update processes key events while the modal is open.
func (m *ConfirmModal) Update(msg tea.KeyMsg) (confirmed bool, canceled bool, cmd tea.Cmd) {
	if !m.Active {
		return false, false, nil
	}

	key := msg.String()
	if key == "esc" {
		m.Close()
		return false, true, nil
	}

	if m.Mode == fsutil.ModeTrash {
		switch key {
		case "y", "Y", "enter":
			return true, false, nil
		case "n", "N":
			m.Close()
			return false, true, nil
		}
		return false, false, nil
	}

	if key == "enter" {
		if strings.TrimSpace(m.Input.Value()) == "DELETE" {
			return true, false, nil
		}
		m.ErrMsg = "Type DELETE in uppercase to confirm."
		return false, false, nil
	}

	var tiCmd tea.Cmd
	m.Input, tiCmd = m.Input.Update(msg)
	m.ErrMsg = ""
	return false, false, tiCmd
}

// View renders the modal dialog centered within width by height.
func (m *ConfirmModal) View(width, height int) string {
	if !m.Active {
		return ""
	}

	borderColor := colorCaution
	headerStyle := badgeCautionStyle
	if m.Mode == fsutil.ModePermanent {
		borderColor = colorDanger
		headerStyle = badgeTrashStyle
	}

	boxWidth := 68
	if width > 0 && width-6 < boxWidth {
		boxWidth = width - 6
	}
	if boxWidth < 34 {
		boxWidth = 34
	}

	warnStyle := lipgloss.NewStyle().Width(boxWidth - 4)
	if m.CustomWarning {
		warnStyle = toastErrorStyle.Width(boxWidth - 4)
	}
	warnText := warnStyle.Render(format.SanitizeDisplay(m.Warning))

	lines := []string{
		headerStyle.Render(m.Title),
		"",
		fmt.Sprintf("Items: %d   Total: %s", len(m.Items), format.FormatBytes(m.TotalBytes)),
		warnText,
		"",
	}

	limit := 5
	if len(m.Items) < limit {
		limit = len(m.Items)
	}
	for i := 0; i < limit; i++ {
		lines = append(lines, "  • "+format.TruncateMiddle(m.Items[i].Path, 58)+" ("+format.FormatBytes(m.Items[i].Bytes)+")")
	}
	if len(m.Items) > limit {
		lines = append(lines, fmt.Sprintf("  ... and %d more items", len(m.Items)-limit))
	}

	lines = append(lines, "")
	if m.Mode == fsutil.ModeTrash {
		lines = append(lines, normalTextStyle.Render("Press y or Enter to move to Trash. Press n or Esc to cancel."))
	} else {
		lines = append(lines, normalTextStyle.Render("Type DELETE and press Enter to delete permanently. Press Esc to cancel."))
		lines = append(lines, m.Input.View())
		if m.ErrMsg != "" {
			lines = append(lines, toastErrorStyle.Render(m.ErrMsg))
		}
	}

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(1, 2).
		Width(boxWidth).
		Render(strings.Join(lines, "\n"))

	if width <= 0 || height <= 0 {
		return box
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}

func sumTargets(items []DeleteTarget) int64 {
	var total int64
	for _, it := range items {
		total += it.Bytes
	}
	return total
}
