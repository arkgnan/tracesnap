package protocol

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type DOMElementState struct {
	TagName           string            `json:"tagName"`
	InnerText         string            `json:"innerText"`
	OuterHTML         string            `json:"outerHtml"`
	Attributes        map[string]string `json:"attributes"`
	InitialInnerText  string            `json:"initialInnerText"`
	InitialOuterHTML  string            `json:"initialOuterHtml"`
	InitialAttributes map[string]string `json:"initialAttributes"`
}

// BuildStartPickerScript menghasilkan JS overlay interaktif untuk memilih elemen di halaman
func BuildStartPickerScript() string {
	return `(() => {
		if (window.__traceSnapCleanupPicker) {
			window.__traceSnapCleanupPicker();
		}

		const box = document.createElement('div');
		Object.assign(box.style, {
			position: 'fixed',
			pointerEvents: 'none',
			border: '2px solid #0ea5e9',
			backgroundColor: 'rgba(14, 165, 233, 0.14)',
			borderRadius: '4px',
			zIndex: '2147483646',
			transition: 'all 40ms ease-out',
			display: 'none'
		});

		const badge = document.createElement('div');
		Object.assign(badge.style, {
			position: 'fixed',
			pointerEvents: 'none',
			backgroundColor: '#0f172a',
			color: '#38bdf8',
			border: '1px solid #0ea5e9',
			fontFamily: 'monospace',
			fontSize: '11px',
			padding: '2px 6px',
			borderRadius: '4px',
			zIndex: '2147483647',
			display: 'none',
			whiteSpace: 'nowrap'
		});

		document.documentElement.appendChild(box);
		document.documentElement.appendChild(badge);

		let hoveredEl = null;

		const formatLabel = (el) => {
			let lbl = el.tagName.toLowerCase();
			if (el.id) lbl += '#' + el.id;
			const cls = (el.getAttribute('class') || '').trim().split(/\s+/).filter(Boolean).slice(0, 2);
			if (cls.length) lbl += '.' + cls.join('.');
			const r = el.getBoundingClientRect();
			return lbl + ' (' + Math.round(r.width) + '×' + Math.round(r.height) + ')';
		};

		const onMove = (e) => {
			const target = document.elementFromPoint(e.clientX, e.clientY);
			if (!target || target === box || target === badge) return;
			hoveredEl = target;
			const rect = target.getBoundingClientRect();
			box.style.display = 'block';
			box.style.left = rect.left + 'px';
			box.style.top = rect.top + 'px';
			box.style.width = rect.width + 'px';
			box.style.height = rect.height + 'px';

			badge.textContent = formatLabel(target);
			badge.style.display = 'block';
			badge.style.left = Math.max(4, rect.left) + 'px';
			badge.style.top = (rect.top > 26 ? rect.top - 24 : rect.bottom + 4) + 'px';
		};

		const readText = (node) => ('innerText' in node ? (node.innerText || '') : (node.textContent || ''));

		const cleanup = (keepClickShield = false) => {
			document.removeEventListener('pointermove', onMove, true);
			document.removeEventListener('pointerdown', onPick, true);
			document.removeEventListener('keydown', onKey, true);
			box.remove();
			badge.remove();
			delete window.__traceSnapCleanupPicker;
			if (keepClickShield) {
				const swallow = (ev) => {
					ev.preventDefault();
					ev.stopPropagation();
					ev.stopImmediatePropagation();
				};
				document.addEventListener('pointerup', swallow, true);
				document.addEventListener('mouseup', swallow, true);
				setTimeout(() => {
					document.removeEventListener('pointerup', swallow, true);
					document.removeEventListener('mouseup', swallow, true);
					document.removeEventListener('click', blockClick, true);
				}, 320);
			} else {
				document.removeEventListener('click', blockClick, true);
			}
		};

		const blockClick = (e) => {
			e.preventDefault();
			e.stopPropagation();
			e.stopImmediatePropagation();
		};

		const onKey = (e) => {
			if (e.key === 'Escape') {
				cleanup();
				window.__traceSnapPickedPayload = JSON.stringify({ cancelled: true });
			}
		};

		const onPick = (e) => {
			e.preventDefault();
			e.stopPropagation();
			e.stopImmediatePropagation();

			const el = hoveredEl || document.elementFromPoint(e.clientX, e.clientY);
			cleanup(true);
			if (!el) {
				window.__traceSnapPickedPayload = JSON.stringify({ error: 'elemen tidak ditemukan' });
				return;
			}

			window.__traceSnapActiveEl = el;
			const attrs = {};
			for (const attr of el.attributes) {
				attrs[attr.name] = attr.value;
			}

			window.__traceSnapPickedPayload = JSON.stringify({
				tagName: el.tagName.toLowerCase(),
				innerText: readText(el),
				outerHtml: el.outerHTML || '',
				attributes: attrs
			});
		};

		window.__traceSnapPickedPayload = '';
		window.__traceSnapCleanupPicker = cleanup;

		document.addEventListener('pointermove', onMove, true);
		document.addEventListener('pointerdown', onPick, true);
		document.addEventListener('click', blockClick, true);
		document.addEventListener('keydown', onKey, true);
		return 'picker_ready';
	})()`
}

func BuildStopPickerScript() string {
	return `(() => {
		if (window.__traceSnapCleanupPicker) window.__traceSnapCleanupPicker();
		return 'stopped';
	})()`
}

func BuildPollPickedScript() string {
	return `(() => window.__traceSnapPickedPayload || '')()`
}

func BuildMutateElementScript(action, key, value string) string {
	actJSON, _ := json.Marshal(action)
	keyJSON, _ := json.Marshal(key)
	valJSON, _ := json.Marshal(value)

	return fmt.Sprintf(`(() => {
		const action = %s;
		const key = %s;
		const val = %s;

		if (action === 'select_query') {
			let found = null;
			try {
				found = document.querySelector(val);
			} catch (err) {
				return JSON.stringify({ error: 'Invalid CSS selector: ' + (err && err.message ? err.message : String(err)) });
			}
			if (!found) {
				return JSON.stringify({ error: 'No element matched selector: ' + val });
			}
			window.__traceSnapActiveEl = found;
			try {
				found.scrollIntoView({ block: 'center', behavior: 'smooth' });
			} catch (_) {}
		}

		const el = window.__traceSnapActiveEl;
		if (!el) return JSON.stringify({ error: 'belum ada elemen aktif yang dipilih' });

		if (action === 'set_attr') {
			el.setAttribute(key, val);
			if (key === 'value' && 'value' in el) el.value = val;
		} else if (action === 'remove_attr') {
			el.removeAttribute(key);
		} else if (action === 'set_text') {
			if ('innerText' in el) {
				el.innerText = val;
			} else {
				el.textContent = val;
			}
		} else if (action === 'set_html') {
			if (el === document.documentElement) {
				return JSON.stringify({ error: 'tidak dapat mengganti outerHTML elemen root <html>' });
			}
			const parent = el.parentElement;
			if (parent) {
				const tpl = document.createElement('template');
				tpl.innerHTML = val.trim();
				const firstEl = tpl.content.firstElementChild;
				if (firstEl) {
					el.replaceWith(tpl.content);
					window.__traceSnapActiveEl = firstEl;
				}
			}
		}

		const cur = window.__traceSnapActiveEl;
		const attrs = {};
		for (const attr of cur.attributes) {
			attrs[attr.name] = attr.value;
		}

		return JSON.stringify({
			tagName: cur.tagName.toLowerCase(),
			innerText: 'innerText' in cur ? (cur.innerText || '') : (cur.textContent || ''),
			outerHtml: cur.outerHTML || '',
			attributes: attrs
		});
	})()`, string(actJSON), string(keyJSON), string(valJSON))
}

// DOMInspector mengelola siklus element picker, baseline diff, dan mutasi DOM bersama untuk CDP & Firefox.
type DOMInspector struct {
	mu           sync.Mutex
	pickerCancel chan struct{}
	baseline     *DOMElementState
}

type domScriptPayload struct {
	Cancelled  bool              `json:"cancelled"`
	Error      string            `json:"error"`
	TagName    string            `json:"tagName"`
	InnerText  string            `json:"innerText"`
	OuterHTML  string            `json:"outerHtml"`
	Attributes map[string]string `json:"attributes"`
}

func cloneAttrMap(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (p domScriptPayload) toState(base *DOMElementState) DOMElementState {
	attrs := cloneAttrMap(p.Attributes)
	state := DOMElementState{
		TagName:    p.TagName,
		InnerText:  p.InnerText,
		OuterHTML:  p.OuterHTML,
		Attributes: attrs,
	}
	if base != nil {
		state.InitialInnerText = base.InitialInnerText
		state.InitialOuterHTML = base.InitialOuterHTML
		state.InitialAttributes = cloneAttrMap(base.InitialAttributes)
	} else {
		state.InitialInnerText = p.InnerText
		state.InitialOuterHTML = p.OuterHTML
		state.InitialAttributes = cloneAttrMap(attrs)
	}
	return state
}

func (d *DOMInspector) StopPolling() {
	d.mu.Lock()
	ch := d.pickerCancel
	d.pickerCancel = nil
	d.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (d *DOMInspector) CancelPicker(eval func(string) (string, error)) error {
	d.StopPolling()
	if eval != nil {
		_, _ = eval(BuildStopPickerScript())
	}
	return nil
}

func (d *DOMInspector) StartPicker(
	eval func(string) (string, error),
	isClosed func() bool,
	onPicked func(state DOMElementState, err error),
) error {
	d.StopPolling()

	if _, err := eval(BuildStartPickerScript()); err != nil {
		return err
	}

	cancelCh := make(chan struct{})
	d.mu.Lock()
	d.pickerCancel = cancelCh
	d.mu.Unlock()

	go func() {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-cancelCh:
				return
			case <-ticker.C:
				if isClosed != nil && isClosed() {
					return
				}
				raw, err := eval(BuildPollPickedScript())
				if err != nil || raw == "" {
					continue
				}

				var payload domScriptPayload
				if err := json.Unmarshal([]byte(raw), &payload); err != nil {
					continue
				}

				d.mu.Lock()
				if d.pickerCancel == cancelCh {
					d.pickerCancel = nil
					close(cancelCh)
				}
				d.mu.Unlock()

				if payload.Cancelled {
					if onPicked != nil {
						onPicked(DOMElementState{}, fmt.Errorf("cancelled"))
					}
					return
				}
				if payload.Error != "" {
					if onPicked != nil {
						onPicked(DOMElementState{}, fmt.Errorf("%s", payload.Error))
					}
					return
				}

				state := payload.toState(nil)
				baseCopy := state
				baseCopy.Attributes = cloneAttrMap(state.Attributes)
				baseCopy.InitialAttributes = cloneAttrMap(state.InitialAttributes)

				d.mu.Lock()
				d.baseline = &baseCopy
				d.mu.Unlock()

				if onPicked != nil {
					onPicked(state, nil)
				}
				return
			}
		}
	}()

	return nil
}

func (d *DOMInspector) Mutate(eval func(string) (string, error), action, key, value string) (DOMElementState, error) {
	raw, err := eval(BuildMutateElementScript(action, key, value))
	if err != nil {
		return DOMElementState{}, err
	}

	var payload domScriptPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return DOMElementState{}, fmt.Errorf("gagal parse respons DOM: %w", err)
	}
	if payload.Error != "" {
		return DOMElementState{}, fmt.Errorf("%s", payload.Error)
	}

	d.mu.Lock()
	base := d.baseline
	state := payload.toState(base)
	if base == nil {
		baseCopy := state
		baseCopy.Attributes = cloneAttrMap(state.Attributes)
		baseCopy.InitialAttributes = cloneAttrMap(state.InitialAttributes)
		d.baseline = &baseCopy
	}
	d.mu.Unlock()

	return state, nil
}

func (d *DOMInspector) SelectBySelector(eval func(string) (string, error), selector string) (DOMElementState, error) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return DOMElementState{}, fmt.Errorf("CSS selector kosong")
	}
	raw, err := eval(BuildMutateElementScript("select_query", "", selector))
	if err != nil {
		return DOMElementState{}, err
	}
	var payload domScriptPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		return DOMElementState{}, fmt.Errorf("gagal parse respons DOM: %w", err)
	}
	if payload.Error != "" {
		return DOMElementState{}, fmt.Errorf("%s", payload.Error)
	}

	state := payload.toState(nil)
	baseCopy := state
	baseCopy.Attributes = cloneAttrMap(state.Attributes)
	baseCopy.InitialAttributes = cloneAttrMap(state.InitialAttributes)

	d.mu.Lock()
	d.baseline = &baseCopy
	d.mu.Unlock()
	return state, nil
}

func (d *DOMInspector) Reset(eval func(string) (string, error)) (DOMElementState, error) {
	d.mu.Lock()
	base := d.baseline
	d.mu.Unlock()
	if base == nil {
		return DOMElementState{}, fmt.Errorf("no active element selected yet")
	}
	return d.Mutate(eval, "set_html", "", base.InitialOuterHTML)
}

func (d *DOMInspector) GetDiff(eval func(string) (string, error)) (DOMPatch, error) {
	d.mu.Lock()
	base := d.baseline
	d.mu.Unlock()
	if base == nil {
		return DOMPatch{HasChanges: false}, nil
	}

	cur, err := d.Mutate(eval, "inspect", "", "")
	if err != nil {
		return DOMPatch{}, err
	}

	keySet := make(map[string]struct{}, len(base.InitialAttributes)+len(cur.Attributes))
	for k := range base.InitialAttributes {
		keySet[k] = struct{}{}
	}
	for k := range cur.Attributes {
		keySet[k] = struct{}{}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var changes []string
	for _, k := range keys {
		oldVal, hadOld := base.InitialAttributes[k]
		newVal, hasNew := cur.Attributes[k]
		switch {
		case hadOld && !hasNew:
			changes = append(changes, fmt.Sprintf("- attr %s=%q", k, oldVal))
		case !hadOld && hasNew:
			changes = append(changes, fmt.Sprintf("+ attr %s=%q", k, newVal))
		case oldVal != newVal:
			changes = append(changes, fmt.Sprintf("- attr %s=%q", k, oldVal))
			changes = append(changes, fmt.Sprintf("+ attr %s=%q", k, newVal))
		}
	}

	if base.InitialInnerText != cur.InnerText {
		changes = append(changes, fmt.Sprintf("- text: %q", base.InitialInnerText))
		changes = append(changes, fmt.Sprintf("+ text: %q", cur.InnerText))
	}

	if len(changes) == 0 && base.InitialOuterHTML == cur.OuterHTML {
		return DOMPatch{HasChanges: false, TargetTag: cur.TagName}, nil
	}
	if len(changes) == 0 {
		changes = append(changes, fmt.Sprintf("- html: %s", base.InitialOuterHTML))
		changes = append(changes, fmt.Sprintf("+ html: %s", cur.OuterHTML))
	}

	header := []string{
		fmt.Sprintf("--- Original <%s>", base.TagName),
		fmt.Sprintf("+++ Modified <%s>", cur.TagName),
		fmt.Sprintf("@@ <%s> @@", cur.TagName),
	}
	return DOMPatch{
		HasChanges: true,
		TargetTag:  cur.TagName,
		DiffText:   strings.Join(append(header, changes...), "\n"),
	}, nil
}
