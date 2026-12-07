// A small TypeScript text kit used as a go-anything fixture.

export function wordCount(text: string): number {
  const words = text.split(/\s+/).filter((w) => w !== '');
  return words.length;
}

export function capitalize(text: string, all: boolean = false): string {
  if (!all) {
    return text.charAt(0).toUpperCase() + text.slice(1);
  }
  return text.split(' ').map((w) => w.charAt(0).toUpperCase() + w.slice(1)).join(' ');
}

export const repeat = (text: string, times: number): string => {
  if (!Number.isInteger(times)) {
    throw new TypeError('times must be an integer');
  }
  if (times < 0) {
    throw new RangeError('times must not be negative');
  }
  return text.repeat(times > 50 ? 50 : times);
};
