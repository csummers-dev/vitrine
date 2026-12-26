<template>
  <Teleport to="body">
    <Transition name="shortcuts">
      <div
        v-if="overlay.isOpen.value"
        class="shortcuts__scrim"
        role="dialog"
        aria-modal="true"
        aria-labelledby="shortcuts-title"
        @click.self="overlay.close"
        @keydown.esc.stop="overlay.close"
      >
        <section ref="dialog" class="shortcuts" tabindex="-1" @click.stop>
          <header class="shortcuts__header">
            <div>
              <h2 id="shortcuts-title" class="shortcuts__title">
                Keyboard shortcuts
              </h2>
              <p class="shortcuts__subtitle">
                Open this list any time from the command palette (<kbd
                  class="shortcuts__inlinekbd"
                  >{{ MOD === "⌘" ? "⌘K" : "Ctrl K" }}</kbd
                >).
              </p>
            </div>
            <button
              type="button"
              class="shortcuts__close"
              aria-label="Close shortcuts overlay"
              @click="overlay.close"
            >
              <Icon name="x" :size="16" />
            </button>
          </header>

          <div class="shortcuts__body" tabindex="0">
            <section
              v-for="group in groups"
              :key="group.id"
              class="shortcuts__group"
            >
              <h3 class="shortcuts__grouptitle">{{ group.label }}</h3>
              <div class="shortcuts__rows">
                <div
                  v-for="(item, i) in group.items"
                  :key="`${group.id}-${i}`"
                  class="shortcuts__row"
                >
                  <div class="shortcuts__keys">
                    <template v-for="(chip, ki) in item.chips" :key="ki">
                      <kbd>{{ chip }}</kbd>
                      <span
                        v-if="item.then && ki < item.chips.length - 1"
                        class="shortcuts__then"
                        >then</span
                      >
                    </template>
                  </div>
                  <div class="shortcuts__desc">{{ item.label }}</div>
                </div>
                <p v-if="group.items.length === 0" class="shortcuts__empty">
                  No shortcuts in this context.
                </p>
              </div>
            </section>
          </div>

          <footer class="shortcuts__footer">
            <span class="shortcuts__hint">
              <kbd class="shortcuts__inlinekbd">Esc</kbd> to close
            </span>
            <button type="button" class="shortcuts__ok" @click="overlay.close">
              Done
            </button>
          </footer>
        </section>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { useShortcutsOverlay } from "@/composables/useShortcutsOverlay";
import { useFocusTrap } from "@/composables/useFocusTrap";
import Icon from "@/components/Icon.vue";

const overlay = useShortcutsOverlay();
const dialog = ref<HTMLElement | null>(null);

// Trap Tab inside the dialog and restore focus to the trigger on close
// (e.g. the `?` keypress moves focus back to wherever the user was).
useFocusTrap(dialog, overlay.isOpen);

// Lock body scroll while open.
watch(
  () => overlay.isOpen.value,
  (open) => {
    document.body.style.overflow = open ? "hidden" : "";
  }
);

// Row shape consumed by the template. `then` inserts the "then" chord
// connector between chips (unused now that all chords are gone, kept for shape).
interface Row {
  chips: string[];
  then: boolean;
  label: string;
}
interface Group {
  id: string;
  label: string;
  items: Row[];
}

// Platform-aware modifier glyphs.
const isMac = /mac|iphone|ipad|ipod/i.test(
  navigator.platform || navigator.userAgent || ""
);
const MOD = isMac ? "⌘" : "Ctrl";
const ALT = isMac ? "⌥" : "Alt";
const SHIFT = isMac ? "⇧" : "Shift";

// WS10: every shortcut is now handled directly (listing keydown / preview
// keydown / drag modifiers) — the dispatcher registry is empty, so this list is
// fully static and curated to match exactly what the app still does.
const GROUPS: Group[] = [
  {
    id: "navigation",
    label: "File listing",
    items: [
      {
        chips: ["↑", "↓"],
        then: false,
        label: "Move selection (← → in grid & gallery)",
      },
      { chips: [`${SHIFT} ↑↓`], then: false, label: "Extend the selection" },
      { chips: ["Home", "End"], then: false, label: "Jump to first / last" },
      {
        chips: ["A–Z"],
        then: false,
        // V2 #3: clarify that type-ahead matches beyond the first character.
        label:
          "Type to jump to a name — keep typing to match a longer prefix; tap the same letter to cycle through matches",
      },
      { chips: ["Enter"], then: false, label: "Open the selected item" },
      { chips: ["/"], then: false, label: "Refresh the current folder" },
      { chips: [`${MOD} A`], then: false, label: "Select all" },
      {
        chips: [`${MOD} X`, `${MOD} C`],
        then: false,
        label: "Cut / copy the selection",
      },
      {
        chips: [`${MOD} V`],
        then: false,
        label: "Paste into the current folder",
      },
      {
        chips: [`${MOD} ${SHIFT} C`],
        then: false,
        label: "Copy the selected item's path",
      },
      {
        chips: ["Esc"],
        then: false,
        label: "Clear selection (and disarm a pending cut)",
      },
      { chips: [`${MOD} I`], then: false, label: "Show or hide details" },
      { chips: [`${MOD} K`], then: false, label: "Open command palette" },
    ],
  },
  {
    id: "preview",
    label: "Preview",
    items: [
      {
        chips: ["←", "→"],
        then: false,
        label: "Previous / next page (PDF, ebook, comic)",
      },
      {
        chips: ["←", "→"],
        then: false,
        label: "Previous / next picture; skip 5 seconds in a video",
      },
      { chips: ["Esc"], then: false, label: "Close the preview" },
    ],
  },
  {
    id: "dragdrop",
    label: "Drag & drop",
    items: [
      {
        chips: [MOD],
        then: false,
        label: "Hold while dragging to copy instead of move",
      },
      {
        chips: [ALT],
        then: false,
        label: "Hold while dragging to drop into the current folder",
      },
    ],
  },
];

const groups = computed(() => GROUPS.filter((g) => g.items.length > 0));
</script>

<style scoped>
.shortcuts__scrim {
  position: fixed;
  inset: 0;
  z-index: 1003; /* above drawer (1002), slide-over (1001), palette (1000) */
  /* RC-1: a modal scrim must DARKEN the page in both themes. Using
     --color-ink-1 (the text color) made the scrim near-white in dark mode
     — a bright wash over the dark UI. Fixed dark wash instead. */
  background: var(--scrim-strong);
  -webkit-backdrop-filter: blur(2px);
  backdrop-filter: blur(2px);
  display: flex;
  align-items: flex-start;
  justify-content: center;
  padding: clamp(40px, 8vh, 96px) 16px 24px;
}

.shortcuts {
  width: 100%;
  max-width: 640px;
  max-height: 80vh;
  display: flex;
  flex-direction: column;
  background: var(--color-surface);
  border: 1px solid var(--color-line);
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-2);
  overflow: hidden;
  font-family: var(--font-sans);
  color: var(--color-ink-1);
  outline: none;
}

.shortcuts__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 16px 18px 12px;
  border-bottom: 1px solid var(--color-line);
}

.shortcuts__title {
  font-size: 15px;
  font-weight: 600;
  margin: 0;
  letter-spacing: -0.005em;
}

.shortcuts__subtitle {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--color-ink-3);
}

.shortcuts__close {
  width: 28px;
  height: 28px;
  border-radius: var(--radius-sm);
  border: 0;
  background: transparent;
  color: var(--color-ink-3);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  transition:
    background-color var(--dur-base) ease,
    color var(--dur-base) ease;
}

.shortcuts__close:hover {
  background: var(--color-hover);
  color: var(--color-ink-1);
}

.shortcuts__close:focus-visible {
  outline: 2px solid var(--color-accent-ring);
  outline-offset: 1px;
}

.shortcuts__body {
  padding: 8px 18px 16px;
  overflow-y: auto;
  flex: 1;
}

.shortcuts__group + .shortcuts__group {
  margin-top: 16px;
}

.shortcuts__grouptitle {
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.06em;
  color: var(--color-ink-3);
  margin: 12px 0 6px;
}

.shortcuts__rows {
  display: flex;
  flex-direction: column;
}

.shortcuts__row {
  display: grid;
  grid-template-columns: 170px 1fr;
  align-items: center;
  gap: 12px;
  padding: 7px 0;
}

.shortcuts__row + .shortcuts__row {
  border-top: 1px solid var(--color-line);
}

.shortcuts__keys {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex-wrap: wrap;
}

.shortcuts__keys kbd,
.shortcuts__inlinekbd {
  font-family: var(--font-mono);
  font-size: 10.5px;
  font-weight: 500;
  padding: 2px 7px;
  border-radius: var(--radius-sm);
  background: var(--color-elevated);
  border: 1px solid var(--color-line);
  color: var(--color-ink-1);
  line-height: 1.4;
  box-shadow: var(--key-edge);
  min-width: 22px;
  text-align: center;
}

.shortcuts__inlinekbd {
  display: inline-block;
}

.shortcuts__then {
  font-size: 11px;
  color: var(--color-ink-3);
  text-transform: lowercase;
  letter-spacing: 0.02em;
}

.shortcuts__desc {
  font-size: 12.5px;
  color: var(--color-ink-2);
  line-height: 1.4;
}

.shortcuts__empty {
  font-size: 12px;
  color: var(--color-ink-3);
  margin: 6px 0 0;
}

.shortcuts__footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 16px;
  border-top: 1px solid var(--color-line);
  background: var(--color-canvas);
}

.shortcuts__hint {
  font-size: 11.5px;
  color: var(--color-ink-3);
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.shortcuts__ok {
  height: 30px;
  padding: 0 14px;
  border-radius: var(--radius-sm);
  background: var(--accent-gradient);
  border: 1px solid var(--color-accent);
  color: var(--color-on-accent);
  font: inherit;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  transition:
    background-color 0.1s ease,
    border-color 0.1s ease;
}

.shortcuts__ok:hover {
  background: var(--accent-gradient-strong);
  border-color: var(--color-accent-strong);
}

.shortcuts__ok:focus-visible {
  outline: 2px solid var(--color-accent-ring);
  outline-offset: 1px;
}

/* Enter / leave — scrim fades + dialog softly lifts. Respects reduced
   motion via the global override added in stage 11a. */
.shortcuts-enter-active,
.shortcuts-leave-active {
  transition: opacity 0.16s ease;
}

.shortcuts-enter-active .shortcuts,
.shortcuts-leave-active .shortcuts {
  transition:
    transform 0.18s cubic-bezier(0.16, 1, 0.3, 1),
    opacity 0.16s ease;
}

.shortcuts-enter-from,
.shortcuts-leave-to {
  opacity: 0;
}

.shortcuts-enter-from .shortcuts,
.shortcuts-leave-to .shortcuts {
  opacity: 0;
  transform: translateY(-6px) scale(0.98);
}
.shortcuts__body:focus-visible {
  outline: 2px solid var(--color-accent-ring);
  outline-offset: -2px;
}
</style>
