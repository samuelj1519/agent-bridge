export interface AnsiSpan {
  text: string;
  fg?: string;
  bg?: string;
  bold?: boolean;
  dim?: boolean;
  italic?: boolean;
  underline?: boolean;
  strike?: boolean;
}

export type AnsiLine = AnsiSpan[];

// WCAG 2.2 AA contrast-calibrated 16-color palettes (>= 4.5:1 on light #f8fafc and dark #0f172a).
export const LIGHT_16: readonly string[] = [
  '#1e293b', // 0 black
  '#b91c1c', // 1 red
  '#15803d', // 2 green
  '#a16207', // 3 yellow/amber
  '#1d4ed8', // 4 blue
  '#7e22ce', // 5 magenta
  '#0e7490', // 6 cyan
  '#475569', // 7 white (dim slate on light bg)
  '#475569', // 8 bright black (gray)
  '#dc2626', // 9 bright red
  '#166534', // 10 bright green
  '#92400e', // 11 bright yellow
  '#2563eb', // 12 bright blue
  '#9333ea', // 13 bright magenta
  '#0369a1', // 14 bright cyan
  '#0f172a', // 15 bright white (deep ink on light bg)
];

export const DARK_16: readonly string[] = [
  '#94a3b8', // 0 black (WCAG AA >= 4.5:1 slate on dark #0f172a)
  '#f87171', // 1 red
  '#4ade80', // 2 green
  '#facc15', // 3 yellow
  '#60a5fa', // 4 blue
  '#c084fc', // 5 magenta
  '#22d3ee', // 6 cyan
  '#e2e8f0', // 7 white
  '#cbd5e1', // 8 bright black (distinct lighter slate on dark bg)
  '#fca5a5', // 9 bright red
  '#86efac', // 10 bright green
  '#fde047', // 11 bright yellow
  '#93c5fd', // 12 bright blue
  '#d8b4fe', // 13 bright magenta
  '#67e8f9', // 14 bright cyan
  '#f8fafc', // 15 bright white
];

function clampByte(n: number): number {
  if (!Number.isFinite(n)) return 0;
  return Math.max(0, Math.min(255, Math.round(n)));
}

function relativeLuminance(r: number, g: number, b: number): number {
  const lin = (v: number) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

// Keep extreme TrueColor / 256-color foregrounds legible when terminal theme mismatches DSH theme.
function adjustFgForTheme(r: number, g: number, b: number, dark: boolean): string {
  const lum = relativeLuminance(r, g, b);
  if (!dark && lum > 0.42) {
    // Darken bright foregrounds (designed for dark terminals) so they pass contrast on light surfaces.
    const factor = 0.52;
    return `rgb(${clampByte(r * factor)}, ${clampByte(g * factor)}, ${clampByte(b * factor)})`;
  }
  if (dark && lum < 0.08) {
    // Lift very dark foregrounds on dark surfaces.
    return `rgb(${clampByte(r + 110)}, ${clampByte(g + 110)}, ${clampByte(b + 110)})`;
  }
  return `rgb(${clampByte(r)}, ${clampByte(g)}, ${clampByte(b)})`;
}

function color256(idx: number, dark: boolean, isFg: boolean): string | undefined {
  if (!Number.isFinite(idx) || idx < 0 || idx > 255) return undefined;
  if (idx < 16) return (dark ? DARK_16 : LIGHT_16)[idx];
  if (idx >= 232) {
    const v = 8 + (idx - 232) * 10;
    return isFg ? adjustFgForTheme(v, v, v, dark) : `rgb(${v}, ${v}, ${v})`;
  }
  const n = idx - 16;
  const rIdx = Math.floor(n / 36);
  const gIdx = Math.floor((n % 36) / 6);
  const bIdx = n % 6;
  const toVal = (c: number) => (c === 0 ? 0 : 55 + c * 40);
  const r = toVal(rIdx);
  const g = toVal(gIdx);
  const b = toVal(bIdx);
  return isFg ? adjustFgForTheme(r, g, b, dark) : `rgb(${r}, ${g}, ${b})`;
}

interface SgrState {
  fg?: string;
  bg?: string;
  bold: boolean;
  dim: boolean;
  italic: boolean;
  underline: boolean;
  strike: boolean;
  inverse: boolean;
}

function defaultSgrState(): SgrState {
  return {
    fg: undefined,
    bg: undefined,
    bold: false,
    dim: false,
    italic: false,
    underline: false,
    strike: false,
    inverse: false,
  };
}

function applySgrParams(state: SgrState, rawParams: string, dark: boolean): void {
  if (!rawParams) {
    Object.assign(state, defaultSgrState());
    return;
  }
  const tokens = rawParams.split(';');
  const pal = dark ? DARK_16 : LIGHT_16;

  for (let i = 0; i < tokens.length; i++) {
    const tok = tokens[i];
    if (tok === '') {
      Object.assign(state, defaultSgrState());
      continue;
    }

    // Handle ITU T.416 colon-delimited SGR forms: 38:5:n, 38:2::r:g:b, 38:2:r:g:b, 48:..., 4:3
    if (tok.includes(':')) {
      const sub = tok.split(':');
      const head = Number.parseInt(sub[0], 10);
      if (head === 4) {
        const subMode = Number.parseInt(sub[1] || '1', 10);
        state.underline = subMode !== 0;
      } else if (head === 38 || head === 48) {
        const isFg = head === 38;
        const mode = Number.parseInt(sub[1] || '', 10);
        let color: string | undefined;
        if (mode === 5 && sub.length >= 3) {
          color = color256(Number.parseInt(sub[2], 10), dark, isFg);
        } else if (mode === 2) {
          // 38:2:<colorspace>:r:g:b (6 parts) or 38:2:r:g:b (5 parts)
          const offset = sub.length >= 6 ? 3 : 2;
          if (sub.length >= offset + 3) {
            const r = clampByte(Number.parseInt(sub[offset], 10));
            const g = clampByte(Number.parseInt(sub[offset + 1], 10));
            const b = clampByte(Number.parseInt(sub[offset + 2], 10));
            color = isFg ? adjustFgForTheme(r, g, b, dark) : `rgb(${r}, ${g}, ${b})`;
          }
        }
        if (color) {
          if (isFg) state.fg = color;
          else state.bg = color;
        }
      }
      continue;
    }

    const code = Number.parseInt(tok, 10);
    if (!Number.isFinite(code)) continue;

    switch (code) {
      case 0:
        Object.assign(state, defaultSgrState());
        break;
      case 1:
        state.bold = true;
        break;
      case 2:
        state.dim = true;
        break;
      case 3:
        state.italic = true;
        break;
      case 4:
        state.underline = true;
        break;
      case 7:
        state.inverse = true;
        break;
      case 9:
        state.strike = true;
        break;
      case 22:
        state.bold = false;
        state.dim = false;
        break;
      case 23:
        state.italic = false;
        break;
      case 24:
        state.underline = false;
        break;
      case 27:
        state.inverse = false;
        break;
      case 29:
        state.strike = false;
        break;
      case 39:
        state.fg = undefined;
        break;
      case 49:
        state.bg = undefined;
        break;
      case 38:
      case 48: {
        const isFg = code === 38;
        const mode = Number.parseInt(tokens[i + 1] || '', 10);
        if (mode === 5 && i + 2 < tokens.length) {
          const c = color256(Number.parseInt(tokens[i + 2], 10), dark, isFg);
          if (c) {
            if (isFg) state.fg = c;
            else state.bg = c;
          }
          i += 2;
        } else if (mode === 2 && i + 4 < tokens.length) {
          const r = clampByte(Number.parseInt(tokens[i + 2], 10));
          const g = clampByte(Number.parseInt(tokens[i + 3], 10));
          const b = clampByte(Number.parseInt(tokens[i + 4], 10));
          const c = isFg ? adjustFgForTheme(r, g, b, dark) : `rgb(${r}, ${g}, ${b})`;
          if (isFg) state.fg = c;
          else state.bg = c;
          i += 4;
        }
        break;
      }
      default:
        if (code >= 30 && code <= 37) state.fg = pal[code - 30];
        else if (code >= 90 && code <= 97) state.fg = pal[code - 90 + 8];
        else if (code >= 40 && code <= 47) state.bg = pal[code - 40];
        else if (code >= 100 && code <= 107) state.bg = pal[code - 100 + 8];
        break;
    }
  }
}

function makeSpan(text: string, state: SgrState, dark: boolean): AnsiSpan {
  let fg = state.fg;
  let bg = state.bg;
  if (state.inverse) {
    const defFg = dark ? '#e2e8f0' : '#0f172a';
    const defBg = dark ? '#0f172a' : '#f8fafc';
    const nextFg = bg || defBg;
    const nextBg = fg || defFg;
    fg = nextFg;
    bg = nextBg;
  }
  const span: AnsiSpan = { text };
  if (fg) span.fg = fg;
  if (bg) span.bg = bg;
  if (state.bold) span.bold = true;
  if (state.dim) span.dim = true;
  if (state.italic) span.italic = true;
  if (state.underline) span.underline = true;
  if (state.strike) span.strike = true;
  return span;
}

const SGR_REGEX = /\x1b\[([0-9;:]*)m/g;

// Deterministic single-line semantic highlighter for plain-text backends (e.g., herdr-core / rex fallback).
export function highlightPlainLine(line: string, dark: boolean): AnsiLine {
  if (!line) return [{ text: '' }];
  const pal = dark ? DARK_16 : LIGHT_16;
  const trimmed = line.trimStart();

  if (line.startsWith('@@') && line.includes('@@', 2)) {
    return [{ text: line, fg: pal[6], bold: true }];
  }
  if (line.startsWith('+') && !line.startsWith('+++')) {
    return [{ text: line, fg: pal[2] }];
  }
  if (line.startsWith('-') && !line.startsWith('---')) {
    return [{ text: line, fg: pal[1] }];
  }
  if (/^(?:FAIL\b|Error:|error:|panic:|fatal:|✗)/i.test(trimmed)) {
    return [{ text: line, fg: pal[1], bold: true }];
  }
  if (/^(?:PASS\b|ok\s+\S|✓)/.test(trimmed)) {
    return [{ text: line, fg: pal[2], bold: true }];
  }
  if (/^[─━═┄┈\-]{6,}$/.test(trimmed)) {
    return [{ text: line, dim: true }];
  }
  if (/^(?:\$|❯|›|>)\s/.test(trimmed)) {
    const idx = line.indexOf(trimmed[0]);
    return [
      ...(idx > 0 ? [{ text: line.slice(0, idx) }] : []),
      { text: line.slice(idx, idx + 1), fg: pal[4], bold: true },
      { text: line.slice(idx + 1) },
    ];
  }
  // Highlight inline file:line references cleanly.
  const fileMatch = /([A-Za-z0-9_./-]+\.[A-Za-z0-9]{1,6}:\d+)/.exec(line);
  if (fileMatch && fileMatch.index !== undefined) {
    const start = fileMatch.index;
    const end = start + fileMatch[0].length;
    const out: AnsiLine = [];
    if (start > 0) out.push({ text: line.slice(0, start) });
    out.push({ text: fileMatch[0], fg: pal[6], underline: true });
    if (end < line.length) out.push({ text: line.slice(end) });
    return out;
  }
  return [{ text: line }];
}

export function parseANSILines(text: string, isANSI: boolean, dark: boolean): AnsiLine[] {
  if (!text) return [];
  const rawLines = text.split('\n');
  if (!isANSI) {
    return rawLines.map((line) => highlightPlainLine(line, dark));
  }

  const state = defaultSgrState();
  return rawLines.map((line) => {
    if (!line) return [{ text: '' }];
    const spans: AnsiLine = [];
    SGR_REGEX.lastIndex = 0;
    let lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = SGR_REGEX.exec(line)) !== null) {
      if (match.index > lastIndex) {
        spans.push(makeSpan(line.slice(lastIndex, match.index), state, dark));
      }
      applySgrParams(state, match[1] || '', dark);
      lastIndex = SGR_REGEX.lastIndex;
    }
    if (lastIndex < line.length) {
      spans.push(makeSpan(line.slice(lastIndex), state, dark));
    }
    return spans.length > 0 ? spans : [{ text: '' }];
  });
}
