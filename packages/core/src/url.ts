const TRACKING_PARAMS = new Set([
  'utm_source',
  'utm_medium',
  'utm_campaign',
  'utm_term',
  'utm_content',
  'gh_src',
  'ref',
  'referer',
  'referrer',
  'source',
  'src',
  'lever-origin',
  'lever-source',
  'lever-via',
  'fbclid',
  'gclid',
  'mc_cid',
  'mc_eid',
]);

/**
 * Normalises a job posting URL for idempotency keys:
 * - lowercases protocol and host
 * - strips hash fragments and trailing slashes
 * - strips known tracking query parameters while keeping job-identifying params
 * - sorts remaining query parameters deterministically
 */
export function normalizeJobUrl(rawUrl: string): string {
  const trimmed = rawUrl.trim();
  if (!trimmed) {
    throw new Error('Job URL must not be empty');
  }

  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    throw new Error(`Invalid job URL: ${trimmed}`);
  }

  parsed.hash = '';

  if (parsed.protocol === 'file:') {
    const cleanedPath = parsed.pathname.replace(/\/+$/, '');
    return `file://${cleanedPath}`;
  }

  parsed.hostname = parsed.hostname.toLowerCase();

  const keptParams: Array<[string, string]> = [];
  for (const [key, value] of parsed.searchParams.entries()) {
    const lowerKey = key.toLowerCase();
    if (lowerKey.startsWith('utm_') || TRACKING_PARAMS.has(lowerKey)) {
      continue;
    }
    keptParams.push([key, value]);
  }
  keptParams.sort(([aKey, aVal], [bKey, bVal]) =>
    aKey === bKey ? aVal.localeCompare(bVal) : aKey.localeCompare(bKey),
  );

  parsed.search = '';
  for (const [key, value] of keptParams) {
    parsed.searchParams.append(key, value);
  }

  let pathname = parsed.pathname.replace(/\/+$/, '');
  if (!pathname) {
    pathname = '/';
  }
  parsed.pathname = pathname;

  const query = parsed.search;
  const host = parsed.port ? `${parsed.hostname}:${parsed.port}` : parsed.hostname;
  return `${parsed.protocol}//${host}${pathname === '/' ? '' : pathname}${query}`;
}
