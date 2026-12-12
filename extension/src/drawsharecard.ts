import type { ShareCard, Tone } from "./sharecard";

const CARD_WIDTH = 640;
const CARD_PADDING = 36;
const CARD_ROW = 44;
const CARD_FONT = '-apple-system, "PingFang SC", "Noto Sans SC", "Segoe UI", sans-serif';
const TONE_COLOR: Record<Tone, string> = { good: "#15803d", bad: "#b91c1c", muted: "#667085" };

/** Fixed light colors: the picture is for other people's screens, not for this popup's theme. */
export function drawShareCard(canvas: HTMLCanvasElement, card: ShareCard): void {
  canvas.width = CARD_WIDTH;
  canvas.height = CARD_PADDING * 2 + 96 + card.rows.length * CARD_ROW + 24 + card.footer.length * 30;
  const pen = canvas.getContext("2d")!;
  pen.fillStyle = "#ffffff";
  pen.fillRect(0, 0, canvas.width, canvas.height);
  pen.textBaseline = "top";

  pen.fillStyle = "#c2410c";
  pen.font = `700 22px ${CARD_FONT}`;
  pen.fillText("归途 Guitu", CARD_PADDING, CARD_PADDING);
  pen.fillStyle = "#1d2433";
  pen.font = `700 28px ${CARD_FONT}`;
  pen.fillText(card.title, CARD_PADDING, CARD_PADDING + 34);
  pen.fillStyle = "#667085";
  pen.font = `18px ${CARD_FONT}`;
  pen.fillText(card.date, CARD_PADDING, CARD_PADDING + 72);

  let top = CARD_PADDING + 108;
  for (const row of card.rows) {
    pen.strokeStyle = "#e4e0d6";
    pen.beginPath();
    pen.moveTo(CARD_PADDING, top - 8);
    pen.lineTo(CARD_WIDTH - CARD_PADDING, top - 8);
    pen.stroke();
    pen.textAlign = "left";
    pen.fillStyle = "#1d2433";
    pen.font = `22px ${CARD_FONT}`;
    pen.fillText(row.name, CARD_PADDING, top);
    pen.textAlign = "right";
    pen.fillStyle = TONE_COLOR[row.tone];
    pen.font = `600 20px ${CARD_FONT}`;
    pen.fillText(row.label, CARD_WIDTH - CARD_PADDING, top);
    top += CARD_ROW;
  }
  pen.textAlign = "left";
  pen.fillStyle = "#1d2433";
  pen.font = `18px ${CARD_FONT}`;
  for (const line of card.footer) {
    pen.fillText(line, CARD_PADDING, top + 8);
    top += 30;
  }
}
