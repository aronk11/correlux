# Correlux UX review — 2026-09-08

Reviewed the terminal UI implementation against the incident workflow in SPEC.md:
identify an unhealthy application, diagnose it, inspect resources and logs,
choose an action, and verify recovery. This is a code and rendered-fixture
review, not a usability study with engineers or a live production-cluster test.

## Implemented

| Problem | Change | Operator benefit |
| --- | --- | --- |
| Menus could replace the visible workspace: independently composed Lip Gloss layers ignored their offsets. | Compose the base and positioned overlay through the compositor. | Cluster identity and background stay visible; clicks agree with the rendered menu. |
| Main destinations were discoverable mostly through a crowded shortcut footer. | Persistent compact navigation below context and breadcrumbs, with mouse targets and configured shortcut labels on wide terminals. | Predictable locations for applications, resources, usage, events, fleet and commands. |
| Commands competed with the investigation for the centre of the screen. | Bottom command dock with the selected subject in its title. | The top of the current workspace remains visible; Escape returns immediately. |
| Generic cluster navigation ranked ahead of relevant inspection actions. | Boost applicable WHY, logs, YAML and copy commands. | Faster access to evidence without promoting destructive actions. |
| WHY and pod logs indexed unfiltered data using the filtered cursor. | Resolve the visible row; disable generic WHY without an application target. | Diagnosis and logs belong to the resource the engineer actually selected. |
| The header block ran into the table below it, and the count of what the breadcrumb pointed at was glued into the crumb itself. | Close the block with a rule; print the count at the end of the breadcrumb line, muted. | The frame reads as chrome and content rather than as five header rows, and the crumb names a place again. |
| Navigation labels, shortcuts and the context badge were each spaced differently, and the badge indented the first line past the two below it. | One gutter between navigation items, shortcuts in the key style used everywhere else, no indent on the context. | The header block has one left edge and one rhythm. |
| The browser demo sized its terminal from a single measured glyph, so the frame was a column too wide and the right-hand end of the header was clipped — and below sixty columns it could only be scrolled sideways. | Measure a long run of glyphs, size from the viewport's real inner width, and shrink the type when the phone is narrower than the sixty-column floor. | The whole frame is visible on a laptop and on a phone. |
| The demo repeated the terminal's own footer as on-screen buttons on machines that have a keyboard. | Show the on-screen keys only on narrow or touch devices. | Desktop readers see the interface, not a second toolbar. |
| Escape meant "one step back" on some screens and "jump home" on others: it left the WHY explanation for the dashboard, skipping the application it explains. | One back key with one meaning, everywhere; home is the Apps key. | Leaving a screen no longer risks losing the investigation. |
| The bottom row said "Esc Back" — or nothing at all — so the only way to learn where back went was to press it. | The bar names the destination: "Esc payments", "Esc Pods", "Esc Applications". | The way out is legible before it is taken. |
| The navigation bar and the status bar advertised the same shortcuts, and the help listed four different, partly wrong descriptions of Escape. | A shortcut is printed once, in the bar that has room for it; the help states the rule once. | The bottom row is free for what this screen does. |
| An unreachable cluster still offered Enter, WHY, grouping and the filter, with the cluster switcher buried among them. | Keys that act on a row are offered only while there is a row. | On a broken connection, every key on screen does something. |
| Menu clicks could reach entries below the visible list. | Bound both selector viewport and overlay hit area. | Footers and borders cannot execute invisible commands. |
| Leaving logs jumped to an object or the dashboard. | Remember the originating view and return there on Escape. | WHY → logs → WHY and table → logs → table preserve the investigation. |
| Navigation to applications or usage could leave streams running. | Cancel log and fleet streams when leaving for those destinations. | Background requests follow the operator's workspace. |

## Design decisions

Keep a horizontal navigation bar rather than a permanent sidebar: terminal
columns are valuable for resource names, namespaces, failure reasons and logs.
Reserve colour and explicit status words for operational meaning. The active
navigation item also has brackets, so it remains identifiable without colour.

Commands, resource pickers and confirmations remain transient UI. Logs and
large YAML documents retain the full body area because their content benefits
from the available width. Returning from logs must be reliable before adding
multiple simultaneous panes. That condition was met by the sibling
navigation of [ADR 23](adr/0023-consistent-sibling-navigation.md), and panes were
added afterwards ([ADR 33](adr/0033-panes-and-tabs.md)).

## Follow-up priorities

These remain product work, not claims made by this change:

1. Make the investigation itself a stable workspace with resource, diagnosis,
   events and logs tabs. Keep selection, filters and scroll per view, with a
   wide-terminal split view as an option. Avoid silently interpreting a filter
   against unrelated columns after navigation. *Partly done since
   ([ADR 33](adr/0033-panes-and-tabs.md)): panes whose logs, diagnosis, details
   and events follow the selection, an incident layout, and tabs, each pane
   keeping its own selection, filter and scroll. Not done: a shell inside a
   pane, and two clusters in one session, which is what the fleet is for. The
   filter-against-unrelated-columns point has not been revisited.*
2. Extend mouse support to application/resource rows, relationship links and
   sorting headers. A click should select; opening or mutation should remain
   a separate deliberate action.
3. Add contextual help that scrolls. The current fixed-height help can clip
   later sections; commands remain searchable in the palette.
4. Show data freshness and evidence gaps beside affected results. Distinguish
   timed reloads from watches, missing metrics from zero usage, and Kubernetes
   events from observed changes.
5. Validate with cloud engineers on incident tasks: time to correct diagnosis,
   wrong-target actions, backtracking, keyboard discovery and recovery checks.
   Include an 80-column SSH session, restricted RBAC, unavailable metrics and
   large resource lists.

The regression suite covers 60×12, 80×24, 110×32 and 180×50 layouts, rendered
palette position, mouse isolation, filtered action targets and log return paths.

# Correlux UX review — 2026-09-23

A second pass over the rendered frames (`task frames`, plus the object, logs,
events, fleet and read-only screens driven from tests), read as an on-call
engineer in the middle of an incident.

## Implemented

| Problem | Change | Operator benefit |
| --- | --- | --- |
| The help overlay cut descriptions off mid-word at 76 columns ("read-on", "and save" missing). | Descriptions wrap under themselves; the overlay may grow to 100 columns and 32 rows. | Every key's explanation is readable in full. |
| The help mixed fleet-only keys into Navigate, listed `Ctrl+B` twice with two meanings, and put the keys that change a cluster among the ones that read it. | Sections regrouped: navigate, dashboard, inspect, change, logs, fleet, filtering. The change section says when the context refuses changes, and why. | The risky keys are in one place, and a refused key is explained where people look. |
| Session panels truncated values ("2 down, 1 degraded, 2 healt", "config.yaml (no"). | Values wrap under their label. The Session panel states whether changes are allowed here. | The screen that answers "what am I connected to?" answers it whole. |
| The dashboard's Detail column repeated the Pods column ("0 of 3 pods ready" next to `0/3`) whenever no pod state was named. | It shows the leading finding instead ("Service/payments has no ready endpoints"), and a paused rollout on a healthy row. | The row says what is wrong, not what is already beside it. |
| WHY printed one identical evidence line per pod, which pushed "What to check" off an 80×32 screen. | Identical facts about several objects of one kind fold into one entry; Related is one wrapped line. | The commands to run are on the first screen. |
| A second finding — typically what the last rollout changed — sat a screen below the first. | With several findings, WHY lists them all first; a rollout finding offers `U` to roll that Deployment back (not in read-only contexts). | "What changed?" is visible without scrolling, and the counter-move is one key away. |
| The revision chain quoted two image references and was clipped at the terminal edge. | The chain names the field; the values stay in Evidence. | The breadcrumb fits. |
| The object inspector printed a missing creation time as `0001-01-01T00:00:00Z`. | It reads "unknown". | No fact is invented from a zero value. |
| Outside the fleet, the palette showed `Ctrl+O` beside "Scope the fleet to namespaces" — a key that switches this cluster's namespace there — and ranked fleet setup next to "Explain". "Choose the clusters in default" read like the namespace `default`. | Fleet setup ranks by what is typed outside the fleet, advertises its key only in the fleet, and names the fleet group as one. | The palette's key column is always true, and the investigation's commands lead. |

## Follow-up priorities

1. The usability study from the first review (80-column SSH session,
   restricted RBAC, missing metrics) still has to happen with real engineers.

## Implemented afterwards

| Problem | Change | Operator benefit |
| --- | --- | --- |
| The dashboard left most of a tall terminal empty below a short table. | A NEEDS ATTENTION strip lists each unhealthy application's leading finding with its cause (SPEC 4), drawn only in room the table does not need and from findings already computed — no extra request. | What is wrong, and why, is readable from the first screen without opening anything. |
| Palette entries without a shortcut showed their category in the shortcut column, in the same style as keys. | Keys are drawn in the key style; categories are lower-case words in the muted style. | The right-hand column never makes a category look like something to press, with or without colour. |

# Correlux UX review — 2026-12-17

A third pass, this time as somebody who has just installed Correlux: the
command line before the first frame, the first frame, the help, and what
happens when something is wrong. The two earlier reviews looked at the UI in
the middle of an incident and never at how one gets there. Done by running
the binary against missing, empty and mistyped configuration and by reading
the rendered frames; still not a study with real users.

## What a new user meets

- **There is no `init`, and none is needed to start.** `correlux` with a
  working kubeconfig opens the dashboard with sensible defaults. The gap is
  the step after: the config file does not exist, nothing creates it, and the
  only list of options is a code block in the guide.
- **The first frame explains itself.** Navigation with keys, `? Help` and
  `Commands Ctrl+P` are on screen. The help lists forty-odd keys in one
  scroll, ordered by area rather than by what the current screen offers.
- **Failures before the first frame were the weak part.** A typo in the
  config was reported as a kubeconfig failure, in the decoder's words; a
  missing kubeconfig said nothing about where one comes from; a refused read
  looked like a missing file.
- **Output is overview first already.** The dashboard row, then WHY, then
  evidence. What is missing is the same outside the UI: nothing prints a
  status or a diagnosis to a pipe.

## Implemented

| Problem | Change | Benefit |
| --- | --- | --- |
| `correlux doctor` reported `thme: dark` as "kubeconfig … json: unknown field", with the hint to fix the kubeconfig. | A `config` check that names the option, suggests the one meant ("did you mean theme?") and names the file. | The message points at the file that is wrong. |
| A missing or empty kubeconfig ended at "no contexts found". | The error says where a kubeconfig comes from: `--kubeconfig`, `$KUBECONFIG`, the provider CLIs. | A first run without a cluster ends with a next step. |
| A read refused by file mode or by security software looked like any other failure. | Recognised on all three platforms, with what to allow and a page listing every file Correlux touches. | The scanner gets a rule instead of being switched off. |
| An unknown `theme` was replaced by `auto` without a word. | Reported as a config warning, in the UI and in doctor. | A setting somebody believes they have is either honoured or contradicted. |
| `--help` had no examples, and a wrong command ended without pointing at it. | Examples on the root command, `doctor` and `update`; "Run `correlux --help`" after an unknown command or flag. | The five ways to start are readable without the README. |
| Shell completion existed and was mentioned nowhere; `--context` completed nothing. | Documented in the README; `--context` completes from the kubeconfig, without contacting a cluster. | Tab works where people expect it. |
| Doctor did not say which config file was in use. | A `config` line: the path, or "no file; defaults in use". | "Is my config even read?" has an answer. |
| Every rollout turned the dashboard yellow, a fresh deployment was `down`, and a database with no pod hid in "3 of 4 pods ready". | Health rules of [ADR 37](adr/0037-health-waits-for-a-start-and-names-an-outage.md). | The colour means something again, and the row names what is gone. |
| The kubectl command was exportable for one open object only, and running one meant leaving the session. | Export from every screen and a kubectl prompt with completion ([ADR 36](adr/0036-kubectl-prompt-and-named-kubeconfig.md)). | The way from Correlux to a shell, a runbook or a colleague is one step. |

## Proposed, not built

Ordered by benefit for a new user against effort. Effort: S is under a day, M
a few days, L a week or more.

| # | Proposal | Effort | Benefit |
| --- | --- | --- | --- |
| 1 | `correlux config init` writes a commented config with every option at its default; `config validate` checks a file without starting; `config path` prints where it is looked for. | M | High. The config becomes discoverable from the tool, and CI can check a shared team config. |
| 2 | `correlux status [-n ns] [-o json]` and `correlux why <application>`: the dashboard and one diagnosis, printed and exited, with an exit code for "something is down". | L | High. Overview first, details on request, for scripts, CI and people who are not ready for a full-screen tool. It is also the missing half of "what does this tool do?" in a README. |
| 3 | A first-run line in the status bar ("New here? `?` lists the keys, `Ctrl+P` finds everything") for the first few starts. | S–M | Medium. Needs a small state file beside the config, which is the cost. |
| 4 | Help ordered by context: the keys of the current screen first, the rest folded below. | M | Medium. Forty keys in one list is the single most intimidating screen. |
| 5 | `correlux doctor -o json`. | S | Medium. Bug reports and fleet-wide checks; the bug template already asks for doctor's output. |
| 6 | Notarise the macOS binaries and Authenticode-sign the Windows ones. | M, plus certificates | High where endpoint protection is strict. Behaviour is now documented and quieter, but an unsigned binary reading a credential file is still judged on reputation. |
| 7 | A streaming pane for the kubectl prompt, so `logs -f` and `get -w` are not declined. | M | Medium. The log view and the timed refresh cover the common cases. |
| 8 | Show the equivalent kubectl command in every confirmation (scale, restart, delete, cordon, rollback). | S–M | Medium. Teaches kubectl as a side effect and makes a change reproducible in a runbook. |
| 9 | A word of its own for "scaled to zero" instead of `unknown`, which reads as a problem with Correlux. | S | Low to medium. A wording decision more than a code change. |
| 10 | Bool flags print as `--read-only[=true|false]` in `--help`. | S | Low. Comes from the flag library's default; needs a custom usage template. |
| 11 | Namespace completion for `-n`. | S | Low. It would contact the cluster on Tab, which `--context` completion deliberately does not. |

The usability study both earlier reviews asked for is still outstanding, and
is still the only way to learn which of these matter.
