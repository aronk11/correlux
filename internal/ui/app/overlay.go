package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/aronk11/correlux/internal/ui/components"
	"github.com/aronk11/correlux/internal/ui/layout"
)

// activeSelector returns the selector belonging to the open overlay, if any.
func (m *Model) activeSelector() *components.Selector {
	switch m.overlay {
	case overlayPalette:
		return m.cmdPal
	case overlayContexts:
		return m.ctxPicker
	case overlayNamespaces:
		return m.nsPicker
	case overlayResources:
		return m.resPicker
	case overlayFleetPicker:
		return m.fleetPicker
	case overlayFleetNamespaces:
		return m.fleetNSPicker
	case overlaySort:
		return m.sortPicker
	case overlaySplit:
		return m.splitPicker
	case overlayOperations:
		return m.operationsPicker
	default:
		return nil
	}
}

// openOverlay shows a modal, resetting its filter so it always opens in a
// predictable state, and pre-selecting the current value where that helps.
func (m *Model) openOverlay(kind overlayKind) tea.Cmd {
	m.overlay = kind
	switch kind {
	case overlayPalette:
		m.rebuildCommands()
		m.cmdPal.Reset()
		m.cmdPal.Title = "Commands · " + m.commandSubject()
	case overlayContexts:
		m.ctxPicker.Reset()
		m.ctxPicker.SelectID(m.contextName)
	case overlayNamespaces:
		m.nsPicker.Reset()
		if m.allNamespaces {
			m.nsPicker.SelectID(allNamespacesID)
		} else {
			m.nsPicker.SelectID(m.namespace)
		}
		// Namespaces may never have loaded (or may have failed); opening the
		// picker is a good moment to try again.
		if !m.namespaces.HasValue() {
			return m.loadNamespaces()
		}
	case overlayResources:
		m.resPicker.Reset()
		if m.view == viewTable {
			m.resPicker.SelectID(m.resource.FullName())
		}
		if !m.catalog.HasValue() {
			return m.loadCatalog()
		}
	case overlayFleetPicker:
		m.fleetPicker.Title = m.fleetPickerTitle()
		m.fleetPicker.Footer = m.fleetPickerFooter()
		m.fleetPicker.Reset()
	case overlaySort:
		m.sortPicker.Title = "Sort " + m.sortSubject()
		m.sortPicker.Footer = m.sortPickerFooter()
		m.sortPicker.Reset()
		m.sortPicker.SelectID(m.currentSort().column)
	case overlayFleetNamespaces:
		m.fleetNSPicker.Title = m.fleetNamespacePickerTitle()
		m.fleetNSPicker.Footer = m.fleetNamespacePickerFooter()
		m.fleetNSPicker.Reset()
		// The session's own cluster is where most of the offered names come
		// from; opening the picker is a good moment to try again for them.
		if !m.namespaces.HasValue() {
			return m.loadNamespaces()
		}
	case overlayHelp:
		m.helpPort.Reset()
	}
	return nil
}

func (m *Model) closeOverlay() {
	if m.overlay == overlayNamespaces && m.nsChoice != nil {
		m.nsChoice = nil
		m.nsPicker.Title, m.nsPicker.Footer = "Namespaces", ""
	}
	m.overlay = overlayNone
}

// namespaceChoice is what the namespace picker is choosing a namespace for.
type namespaceChoice struct {
	prefer string
	accept func(*Model, string) tea.Cmd
}

// chooseNamespace asks for one namespace with the same list, fuzzy filter and
// "use this name" fallback as the scope switcher — a list to pick from rather
// than a field to type into, because a namespace somebody has to remember and
// spell correctly at 3 a.m. is a namespace they get wrong.
func (m *Model) chooseNamespace(title, note, prefer string, accept func(*Model, string) tea.Cmd) tea.Cmd {
	cmd := m.openOverlay(overlayNamespaces)
	m.nsChoice = &namespaceChoice{prefer: prefer, accept: accept}
	m.nsPicker.Title, m.nsPicker.Footer = title, note
	m.nsPicker.Reset()
	if prefer != "" {
		m.nsPicker.SelectID(prefer)
	}
	return cmd
}

// handleOverlayKey routes a keystroke to the open overlay. It returns
// handled=false when the key belongs to the application (global shortcuts).
func (m *Model) handleOverlayKey(keystroke, text string) (tea.Cmd, bool) {
	switch keystroke {
	case "esc", "ctrl+g":
		if m.overlay == overlayConfirm || m.overlay == overlayPrompt {
			m.cancelPending()
			m.cancelPrompt()
			return nil, true
		}
		m.closeOverlay()
		return nil, true
	case "enter":
		switch m.overlay {
		case overlayConfirm:
			return m.runPending(), true
		case overlayPrompt:
			return m.acceptPrompt(), true
		}
		return m.confirmSelection(), true
	case "tab", "ctrl+t":
		if m.overlay == overlayPrompt && m.promptKubectl {
			if keystroke == "tab" {
				return m.completeKubectl(), true
			}
			return nil, true
		}
		// Picking is Tab rather than Space: the list has a filter in it, and a
		// space belongs to whoever is typing a cluster name.
		if m.overlay == overlayFleetPicker {
			if keystroke == "tab" {
				m.toggleFleetPick()
			} else {
				m.toggleEveryFleetPick()
			}
			return nil, true
		}
		if m.overlay == overlayFleetNamespaces {
			// Ctrl+T clears rather than takes all: "every namespace" is what no
			// ticks already means, and ticking forty of them would mean the
			// same thing at forty times the cost.
			if keystroke == "tab" {
				m.toggleFleetNamespacePick()
			} else {
				m.clearFleetNamespacePicks()
			}
			return nil, true
		}
	}

	// The two overlays that take typed input own every other key while they are
	// open: a replica count must never also be a shortcut.
	switch m.overlay {
	case overlayConfirm:
		if m.pending != nil && m.pending.Challenge != "" {
			_, handled := m.confirmInput.HandleKey(keystroke, text)
			return nil, handled
		}
		return nil, true
	case overlayPrompt:
		if m.promptKubectl && m.kubectlHistoryKey(keystroke) {
			return nil, true
		}
		changed, handled := m.promptInput.HandleKey(keystroke, text)
		if changed {
			m.promptError = ""
			m.refreshPrompt()
		}
		return nil, handled
	}

	if m.overlay == overlayHelp {
		return nil, m.handleHelpKey(keystroke)
	}

	sel := m.activeSelector()
	if sel == nil {
		return nil, false
	}
	return nil, sel.HandleKey(keystroke, text)
}

// confirmSelection applies the highlighted row of the open overlay.
func (m *Model) confirmSelection() tea.Cmd {
	sel := m.activeSelector()
	if sel == nil {
		m.closeOverlay()
		return nil
	}
	// The multi-select pickers apply their ticks rather than the row under the
	// cursor. Enter must save them even when the list itself has nothing to
	// offer — a fleet scoped to nothing is exactly how somebody asks for every
	// namespace back.
	switch m.overlay {
	case overlayFleetPicker:
		return m.saveFleetPick()
	case overlayFleetNamespaces:
		return m.saveFleetNamespaces()
	}

	item, ok := sel.Selected()
	if !ok || item.Disabled {
		return nil
	}

	switch m.overlay {
	case overlayPalette:
		return m.runCommand(item.ID)
	case overlayContexts:
		m.closeOverlay()
		return m.switchContext(item.ID)
	case overlayNamespaces:
		choice := m.nsChoice
		m.closeOverlay()
		if choice != nil {
			if item.ID == allNamespacesID || item.ID == "" {
				return nil
			}
			return choice.accept(m, item.ID)
		}
		return m.switchNamespace(item.ID)
	case overlaySplit:
		m.closeOverlay()
		kind, known := followKindOf(item.ID)
		if !known && item.ID != splitIndependent {
			return nil
		}
		return m.openPane(kind, m.pendingSplit)
	case overlayOperations:
		m.closeOverlay()
		return m.chooseOperation(item.ID)
	case overlaySort:
		m.closeOverlay()
		if item.ID == sortDefaultID {
			return m.clearSort()
		}
		return m.sortBy(item.ID)
	case overlayResources:
		m.closeOverlay()
		// Picked from a fleet screen, the kind is browsed across the fleet
		// rather than in the session's own cluster.
		if m.view == viewFleet || m.view == viewFleetResource {
			return m.openFleetResourceByName(item.ID)
		}
		return m.openResource(item.ID)
	}
	m.closeOverlay()
	return nil
}

// overlayRect is the geometry of the open overlay, used for rendering and for
// translating mouse coordinates into list rows.
func (m *Model) overlayRect() layout.Rect {
	switch m.overlay {
	case overlayPalette:
		rect := layout.Overlay(m.screen, layout.OverlayOptions{
			WidthRatio: 0.9, HeightRatio: 0.45,
			MinWidth: 44, MaxWidth: 110, MinHeight: 8, MaxHeight: 18,
		})
		rect.Height = min(rect.Height, m.fullBody.Height)
		rect.Y = m.screen.Status.Y - rect.Height
		return rect
	case overlayContexts, overlayNamespaces:
		return layout.Overlay(m.screen, layout.OverlayOptions{
			WidthRatio: 0.6, HeightRatio: 0.55,
			MinWidth: 40, MaxWidth: 84, MinHeight: 8, MaxHeight: 20,
		})
	case overlayFleetPicker, overlayFleetNamespaces:
		// Taller than the cluster switcher: this list is read in full rather
		// than filtered down to one row, and the tick marks only mean
		// something next to each other.
		return layout.Overlay(m.screen, layout.OverlayOptions{
			WidthRatio: 0.6, HeightRatio: 0.7,
			MinWidth: 44, MaxWidth: 88, MinHeight: 10, MaxHeight: 24,
		})
	case overlayResources:
		return layout.Overlay(m.screen, layout.OverlayOptions{
			WidthRatio: 0.6, HeightRatio: 0.65,
			MinWidth: 44, MaxWidth: 88, MinHeight: 10, MaxHeight: 24,
		})
	case overlaySplit:
		return layout.Overlay(m.screen, layout.OverlayOptions{
			WidthRatio: 0.5, HeightRatio: 0.5,
			MinWidth: 44, MaxWidth: 76, MinHeight: 10, MaxHeight: 12,
		})
	case overlayOperations:
		// Wide: each row carries the sentence that says what it does.
		return layout.Overlay(m.screen, layout.OverlayOptions{
			WidthRatio: 0.8, HeightRatio: 0.5,
			MinWidth: 44, MaxWidth: 110, MinHeight: 8, MaxHeight: 14,
		})
	case overlaySort:
		// Shorter than the kind picker: this list is one line per column of
		// the table behind it, and a panel taller than its contents reads as
		// a list that failed to load.
		return layout.Overlay(m.screen, layout.OverlayOptions{
			WidthRatio: 0.5, HeightRatio: 0.5,
			MinWidth: 40, MaxWidth: 70, MinHeight: 8, MaxHeight: 18,
		})
	case overlayPrompt:
		return layout.Overlay(m.screen, layout.OverlayOptions{
			WidthRatio: 0.5, HeightRatio: 0.3,
			MinWidth: 40, MaxWidth: 70, MinHeight: 7, MaxHeight: 12,
		})
	case overlayConfirm:
		return layout.Overlay(m.screen, layout.OverlayOptions{
			WidthRatio: 0.6, HeightRatio: 0.45,
			MinWidth: 44, MaxWidth: 84, MinHeight: 9, MaxHeight: 18,
		})
	case overlayHelp:
		return layout.Overlay(m.screen, layout.OverlayOptions{
			WidthRatio: 0.75, HeightRatio: 0.8,
			MinWidth: 46, MaxWidth: 100, MinHeight: 10, MaxHeight: 32,
		})
	default:
		return layout.Rect{}
	}
}

// overlayInnerSize is the room left for content once the overlay's border and
// padding are subtracted — the same arithmetic renderOverlay draws with, so a
// key handler that scrolls an overlay bounds itself against exactly what is
// on screen.
func (m *Model) overlayInnerSize() (width, height int) {
	rect := m.overlayRect()
	width = max(rect.Width-4, 8)   // border + horizontal padding
	height = max(rect.Height-2, 3) // border
	return width, height
}

// handleHelpKey scrolls the help overlay. It owns every key while help is
// open — a fixed-height page that silently ate "j" or "PgDn" because it had
// no scrolling of its own was the bug this exists to fix — closing only on
// the keys that mean "close".
func (m *Model) handleHelpKey(keystroke string) bool {
	_, height := m.overlayInnerSize()
	page := max(height-1, 1)
	switch keystroke {
	case "up", "k":
		m.helpPort.ScrollLines(-1, m.helpLines(), height)
	case "down", "j":
		m.helpPort.ScrollLines(1, m.helpLines(), height)
	case "pgup":
		m.helpPort.ScrollLines(-page, m.helpLines(), height)
	case "pgdown", " ":
		m.helpPort.ScrollLines(page, m.helpLines(), height)
	case "home", "g":
		m.helpPort.Offset = 0
	case "end", "G":
		m.helpPort.ScrollLines(m.helpLines(), m.helpLines(), height)
	case "?", "q", "enter":
		m.closeOverlay()
	}
	return true
}
