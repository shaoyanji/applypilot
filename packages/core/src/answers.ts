import type { JobContext, Profile } from './types.js';

export interface FieldDescriptor {
  label: string;
  name?: string;
  id?: string;
  placeholder?: string;
  inputType?: string;
  required?: boolean;
}

export type DateFormatKind = 'iso' | 'eu' | 'us';

/**
 * Formats an ISO date string (YYYY-MM-DD) into the format expected by an ATS field.
 */
export function formatDateForField(isoDate: string, format: DateFormatKind): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(isoDate.trim());
  if (!match) {
    return isoDate;
  }
  const [, year, month, day] = match;
  switch (format) {
    case 'eu':
      return `${day}.${month}.${year}`;
    case 'us':
      return `${month}/${day}/${year}`;
    case 'iso':
    default:
      return `${year}-${month}-${day}`;
  }
}

export function detectDateFormat(descriptor: FieldDescriptor): DateFormatKind {
  if (descriptor.inputType === 'date') {
    return 'iso';
  }
  const hint = `${descriptor.placeholder ?? ''} ${descriptor.label}`.toLowerCase();
  if (hint.includes('dd.mm.yyyy') || hint.includes('tt.mm.jjjj') || hint.includes('dd/mm/yyyy')) {
    return 'eu';
  }
  if (hint.includes('mm/dd/yyyy')) {
    return 'us';
  }
  return 'iso';
}

function buildFullName(profile: Profile): string {
  return profile.fullName?.trim() || `${profile.firstName} ${profile.lastName}`.trim();
}

/**
 * Maps a form field descriptor + candidate profile + job context to a value.
 * Returns null when no safe, deterministic answer is available.
 */
export function resolveFieldAnswer(
  descriptor: FieldDescriptor,
  profile: Profile,
  job: JobContext,
): string | null {
  const haystack = [descriptor.label, descriptor.name ?? '', descriptor.id ?? '', descriptor.placeholder ?? '']
    .join(' ')
    .replace(/\s+/g, ' ')
    .trim()
    .toLowerCase();

  if (!haystack) {
    return null;
  }

  // 1. Explicit custom regex rules win first.
  if (profile.customAnswers) {
    for (const rule of profile.customAnswers) {
      const re = new RegExp(rule.pattern, 'i');
      if (re.test(haystack)) {
        return rule.answer;
      }
    }
  }

  // 2. Screening answer keyword map.
  if (profile.screeningAnswers) {
    for (const [key, value] of Object.entries(profile.screeningAnswers)) {
      if (haystack.includes(key.toLowerCase())) {
        return value;
      }
    }
  }

  // 3. Standard identity & contact fields.
  if (/\b(first[\s_-]*name|given[\s_-]*name|vorname)\b/.test(haystack)) {
    return profile.firstName;
  }
  if (/\b(last[\s_-]*name|family[\s_-]*name|surname|nachname)\b/.test(haystack)) {
    return profile.lastName;
  }
  if (/\b(full[\s_-]*name|your[\s_-]*name|candidate[\s_-]*name|^name$)\b/.test(haystack) && !haystack.includes('company')) {
    return buildFullName(profile);
  }
  if (/\b(e-?mail)\b/.test(haystack) || descriptor.inputType === 'email') {
    return profile.email;
  }
  if (/\b(phone|telephone|mobile|telefon)\b/.test(haystack) || descriptor.inputType === 'tel') {
    return profile.phone;
  }
  if (/\b(city|stadt)\b/.test(haystack)) {
    return profile.city ?? profile.location;
  }
  if (/\b(country|land)\b/.test(haystack)) {
    return profile.country ?? profile.location;
  }
  if (/\b(location|standort|where are you based|current location)\b/.test(haystack)) {
    return profile.location;
  }

  // 4. Online profiles & portfolio links.
  if (/\blinkedin\b/.test(haystack)) {
    return profile.linkedinUrl ?? null;
  }
  if (/\bgithub\b/.test(haystack)) {
    return profile.githubUrl ?? null;
  }
  if (/\b(portfolio|website|personal[\s_-]*site|homepage)\b/.test(haystack)) {
    return profile.portfolioUrl ?? profile.websiteUrl ?? profile.githubUrl ?? null;
  }

  // 5. Work authorization & visa sponsorship.
  if (/\b(sponsorship|require.*visa|need.*visa)\b/.test(haystack)) {
    if (typeof profile.requiresSponsorship === 'boolean') {
      return profile.requiresSponsorship ? 'Yes' : 'No';
    }
    return null;
  }
  if (/\b(work[\s_-]*authori[sz]ation|legally[\s_-]*authori[sz]ed|eligible to work|right to work)\b/.test(haystack)) {
    return profile.workAuthorization ?? null;
  }

  // 6. Availability, start date & notice period.
  if (/\b(start[\s_-]*date|available[\s_-]*from|earliest[\s_-]*start|eintrittsdatum)\b/.test(haystack)) {
    if (profile.availableFrom) {
      return formatDateForField(profile.availableFrom, detectDateFormat(descriptor));
    }
    return profile.noticePeriod ?? null;
  }
  if (/\b(notice[\s_-]*period|kündigungsfrist)\b/.test(haystack)) {
    return profile.noticePeriod ?? null;
  }

  // 7. Compensation.
  if (/\b(salary|compensation|gehaltsvorstellung|expected[\s_-]*pay)\b/.test(haystack)) {
    return profile.salaryExpectation ?? null;
  }

  // 8. Common free-text screening prompts grounded in job context.
  if (/\b(why.*interested|why.*role|why.*company|motivation|additional[\s_-]*information)\b/.test(haystack)) {
    const role = job.title ? `the ${job.title} role` : 'this role';
    const company = job.company ? ` at ${job.company}` : '';
    return `Interested in ${role}${company} based on strong alignment with platform and automation engineering work.`;
  }

  return null;
}
