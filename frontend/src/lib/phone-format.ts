/**
 * Sanitizes raw phone input to allow only digits and an optional leading '+'.
 */
export function normalizePhoneNumber(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';

  const hasLeadingPlus = trimmed.startsWith('+');
  const digitsOnly = trimmed.replace(/\D/g, '');
  if (!digitsOnly) {
    return hasLeadingPlus ? '+' : '';
  }

  return hasLeadingPlus ? `+${digitsOnly}` : digitsOnly;
}

/**
 * Formats Indonesian phone numbers in real time while preserving readability:
 * - "081234567890" -> "0812 3456 7890"
 * - "+6281234567890" -> "+62 812 3456 7890"
 */
export function formatIndonesianPhone(raw: string): string {
  const normalized = normalizePhoneNumber(raw);
  if (!normalized) return '';

  if (normalized.startsWith('+')) {
    const digits = normalized.slice(1);
    if (!digits) return '+';

    if (digits.startsWith('62')) {
      const rest = digits.slice(2);
      if (!rest) return '+62';

      const firstGroup = rest.slice(0, 3);
      const remaining = rest.slice(3);
      const tailGroups = remaining.match(/.{1,4}/g) ?? [];
      return ['+62', firstGroup, ...tailGroups].filter(Boolean).join(' ');
    }

    const groups = digits.match(/.{1,4}/g) ?? [];
    return `+${groups.join(' ')}`;
  }

  const groups = normalized.match(/.{1,4}/g) ?? [];
  return groups.join(' ');
}

function isSignificantChar(ch: string, index: number): boolean {
  return (ch >= '0' && ch <= '9') || (ch === '+' && index === 0);
}

/**
 * Computes the cursor index in `formattedNext` after `prevText` was edited into `nextText`,
 * keeping cursor placement natural when editing in the middle of a formatted phone number.
 */
export function computeFormattedPhoneCursor(
  prevText: string,
  nextText: string,
  formattedNext: string
): number {
  let prefixLen = 0;
  const minLen = Math.min(prevText.length, nextText.length);
  while (prefixLen < minLen && prevText[prefixLen] === nextText[prefixLen]) {
    prefixLen++;
  }

  let suffixLen = 0;
  while (
    suffixLen < prevText.length - prefixLen &&
    suffixLen < nextText.length - prefixLen &&
    prevText[prevText.length - 1 - suffixLen] === nextText[nextText.length - 1 - suffixLen]
  ) {
    suffixLen++;
  }

  const rawCursor = nextText.length - suffixLen;
  let sigBeforeCursor = 0;
  for (let i = 0; i < rawCursor; i++) {
    if (isSignificantChar(nextText[i], i)) {
      sigBeforeCursor++;
    }
  }

  if (sigBeforeCursor === 0) {
    return 0;
  }

  let seen = 0;
  for (let i = 0; i < formattedNext.length; i++) {
    if (isSignificantChar(formattedNext[i], i)) {
      seen++;
      if (seen === sigBeforeCursor) {
        return i + 1;
      }
    }
  }

  return formattedNext.length;
}
