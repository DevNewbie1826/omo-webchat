import { useId, useState } from "react";
import { IconArrowUp, IconChevron, IconTrash } from "../../components/icons";
import { useT } from "../../i18n";
import type { QueueEngineSummary, QueuePlaceholder, QueueSlotItem } from "./chatSessionTypes";

type QueueClearScope = "webchat" | "engine" | "all";

/** Waiting-state glyph: a small clock, aria-hidden (the row text and title
 *  carry the state). Local to the queue: no other surface clocks yet, so
 *  the shared icon inventory does not need one. */
function IconClock(props: { readonly size?: number | undefined; readonly className?: string | undefined }) {
  const size = props.size ?? 12;
  return (
    <svg
      width={size}
      height={size}
      className={props.className}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="9" />
      <path d="M12 7v5l3 2" />
    </svg>
  );
}

interface QueuePanelProps {
  /** Webchat-owned queued sends, head-first (server queue snapshot order). */
  readonly items: readonly QueueSlotItem[];
  /** Engine queue mirror as reported by the server queue frame. */
  readonly engine: QueueEngineSummary;
  /** Local submissions awaiting their confirming queue frame. */
  readonly placeholders: readonly QueuePlaceholder[];
  readonly onRemove: (itemId: string) => boolean | void;
  readonly onMove: (itemId: string, toIndex: number) => boolean | void;
  readonly onClear: (scope: QueueClearScope) => boolean | void;
}

/**
 * Fixed queue slot between the shelves and the composer: run-time pending
 * feedback lives here, never inside the transcript scrollport. The header
 * stays visible as a compact count; the list expands on demand. Queued items
 * carry a clock glyph and the waiting style so they cannot be mistaken for
 * sent messages; engine-queue rows are a read-only mirror.
 */
export function QueuePanel({ items, engine, placeholders, onRemove, onMove, onClear }: QueuePanelProps) {
  const { t } = useT();
  const [expanded, setExpanded] = useState(false);
  const listId = useId();
  // The engine's live queue event reports its rows but not always the count,
  // so the mirrored rows are themselves evidence of a non-empty engine queue:
  // a parked steer must never render as an absent panel.
  const engineCount = Math.max(engine.pendingMessageCount, engine.ordered.length);
  // A parked steer lands in the running turn, a follow-up waits for the whole
  // run: name them apart whenever the mirrored rows say which is which, and
  // fall back to the bare count when only get_state's number arrived.
  const engineSteer = engine.ordered.filter((row) => row.mode === "steer").length;
  const engineFollowUp = engine.ordered.filter((row) => row.mode === "followUp").length;
  const engineModeLabel = [
    engineSteer > 0 ? t("queue.engineSteer", { count: engineSteer }) : "",
    engineFollowUp > 0 ? t("queue.engineFollowUp", { count: engineFollowUp }) : "",
  ].filter(Boolean).join(" · ");
  const engineLabel = engineModeLabel === "" ? t("queue.engineCount", { count: engineCount }) : engineModeLabel;
  if (items.length === 0 && placeholders.length === 0 && engineCount === 0) return null;
  const count = items.length + placeholders.length;

  return (
    <section className="th-queue" role="region" aria-label={t("queue.region")}>
      <button
        type="button"
        className="th-queue-header"
        aria-expanded={expanded}
        aria-controls={expanded ? listId : undefined}
        onClick={() => setExpanded((open) => !open)}
      >
        <span className="th-queue-title">{t("queue.count", { count })}</span>
        {engineCount > 0 && <span className="th-queue-engine th-queue-engine-chip">{engineLabel}</span>}
        <IconChevron size={12} className={`th-queue-chevron${expanded ? " th-queue-chevron--open" : ""}`} />
      </button>
      {expanded && (
        <div className="th-queue-body" id={listId}>
          <ul className="th-queue-list">
            {items.map((item, index) => (
              <li key={item.id} className="th-queue-row th-queue-row--waiting">
                <IconClock size={12} className="th-queue-wait-glyph" />
                <span className="th-queue-pos">{index + 1}</span>
                <span className="th-queue-text" title={item.text}>{item.text}</span>
                <span className="th-queue-actions">
                  <button
                    type="button"
                    className="th-btn-icon th-queue-btn"
                    aria-label={t("queue.moveUp")}
                    disabled={index === 0}
                    onClick={() => onMove(item.id, index - 1)}
                  >
                    <IconArrowUp size={12} />
                  </button>
                  <button
                    type="button"
                    className="th-btn-icon th-queue-btn th-queue-btn--down"
                    aria-label={t("queue.moveDown")}
                    disabled={index === items.length - 1}
                    onClick={() => onMove(item.id, index + 1)}
                  >
                    <IconArrowUp size={12} />
                  </button>
                  <button
                    type="button"
                    className="th-btn-icon th-queue-btn th-queue-btn--remove"
                    aria-label={t("queue.remove")}
                    onClick={() => onRemove(item.id)}
                  >
                    <IconTrash size={12} />
                  </button>
                </span>
              </li>
            ))}
            {placeholders.map((placeholder) => (
              <li
                key={placeholder.requestId}
                className="th-queue-row th-queue-row--waiting th-queue-row--placeholder"
              >
                <IconClock size={12} className="th-queue-wait-glyph" />
                <span className="th-queue-text" title={placeholder.text}>
                  {t("queue.waiting")}
                  {placeholder.text ? `: ${placeholder.text}` : ""}
                </span>
              </li>
            ))}
            {engine.ordered.map((engineItem, index) => (
              <li key={`engine-${index}`} className="th-queue-row th-queue-row--engine">
                <span className="th-queue-text" title={engineItem.authorName ? `${engineItem.authorName}: ${engineItem.text}` : engineItem.text}>
                  {engineItem.authorName && <span>{engineItem.authorName}: </span>}
                  {engineItem.text}
                </span>
              </li>
            ))}
          </ul>
          <button type="button" className="th-btn th-btn--ghost th-queue-clear" onClick={() => onClear("all")}>
            {t("queue.clearAll")}
          </button>
        </div>
      )}
    </section>
  );
}
