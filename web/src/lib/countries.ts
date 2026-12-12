// Country names and flags. Servers store the ISO 3166-1 alpha-2 code that
// the IP info command returns (e.g. "DE"); the panel shows the full name and
// a flag image. Flags are SVG files from flag-icons (MIT), loaded one by
// one on demand so the panel bundle stays small. Emoji flags are not used
// because Windows does not render them.

const flagLoaders = import.meta.glob<string>('/node_modules/flag-icons/flags/4x3/*.svg', {
  query: '?url',
  import: 'default',
});

const byCode = new Map<string, () => Promise<string>>();
for (const [path, load] of Object.entries(flagLoaders)) {
  const code = path.split('/').pop()!.replace('.svg', '').toUpperCase();
  if (/^[A-Z]{2}$/.test(code)) byCode.set(code, load);
}

let names: Intl.DisplayNames | null = null;
try {
  names = new Intl.DisplayNames(['en'], { type: 'region' });
} catch {
  names = null;
}

/** Normalises a stored country value to an ISO code, or null if it is not one. */
export function countryCode(value: string | null | undefined): string | null {
  const v = (value ?? '').trim().toUpperCase();
  if (!/^[A-Z]{2}$/.test(v) || v === 'NA') return null; // "NA" means unknown in SSHCab
  const name = names?.of(v);
  return name && name !== v ? v : byCode.has(v) ? v : null;
}

/** Full English country name for a code; other values are returned as they are. */
export function countryName(value: string | null | undefined): string {
  const code = countryCode(value);
  if (!code) return (value ?? '').trim();
  return names?.of(code) ?? code;
}

const cache = new Map<string, Promise<string | null>>();

/** URL of the flag image for a code (null when there is none). */
export function flagUrl(code: string): Promise<string | null> {
  const c = code.toUpperCase();
  let p = cache.get(c);
  if (!p) {
    const load = byCode.get(c);
    p = load ? load().catch(() => null) : Promise.resolve(null);
    cache.set(c, p);
  }
  return p;
}

export interface Country {
  code: string;
  name: string;
}

/** All countries with a flag and a known name, sorted by name. */
export function allCountries(): Country[] {
  const out: Country[] = [];
  for (const code of byCode.keys()) {
    // "NA" is Namibia's code, but SSHCab stores NA for "unknown".
    if (code === 'NA') continue;
    const name = names?.of(code);
    if (name && name !== code) out.push({ code, name });
  }
  return out.sort((a, b) => a.name.localeCompare(b.name));
}
