import { existsSync, readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { Window } from 'happy-dom';
import type { PageDriver, PageElement, PageOption } from '@applypilot/core';

export interface FixtureDriverOptions {
  /** Maps realistic HTTPS ATS URLs to local HTML fixture paths for offline replay. */
  fixtureMap?: Record<string, string>;
}

interface DomElementLike {
  tagName: string;
  id: string;
  textContent: string | null;
  value?: string;
  checked?: boolean;
  disabled?: boolean;
  hidden?: boolean;
  options?: ArrayLike<{ value: string; textContent: string | null; selected: boolean }>;
  getAttribute(name: string): string | null;
  setAttribute(name: string, value: string): void;
  closest(selector: string): DomElementLike | null;
  querySelectorAll(selector: string): ArrayLike<DomElementLike>;
  dispatchEvent(event: unknown): boolean;
  ownerDocument: {
    querySelector(selector: string): DomElementLike | null;
  };
}

class FixtureElement implements PageElement {
  private readonly attachedFiles: string[] = [];

  constructor(
    private readonly el: DomElementLike,
    private readonly driver: FixturePageDriver,
  ) {}

  async tagName(): Promise<string> {
    return this.el.tagName;
  }

  async getAttribute(name: string): Promise<string | null> {
    return this.el.getAttribute(name);
  }

  async textContent(): Promise<string> {
    return this.el.textContent ?? '';
  }

  async isVisible(): Promise<boolean> {
    if (this.el.hidden) {
      return false;
    }
    const style = (this.el.getAttribute('style') ?? '').replace(/\s+/g, '').toLowerCase();
    if (style.includes('display:none') || style.includes('visibility:hidden')) {
      return false;
    }
    if (this.el.getAttribute('aria-hidden') === 'true') {
      return false;
    }
    return true;
  }

  async isDisabled(): Promise<boolean> {
    return Boolean(this.el.disabled) || this.el.getAttribute('disabled') !== null;
  }

  async fill(value: string): Promise<void> {
    this.el.value = value;
    this.el.setAttribute('value', value);
  }

  async check(): Promise<void> {
    this.el.checked = true;
    this.el.setAttribute('checked', 'checked');
  }

  async click(): Promise<void> {
    const tag = this.el.tagName.toLowerCase();
    const type = (this.el.getAttribute('type') ?? '').toLowerCase();
    if (tag === 'button' || (tag === 'input' && type === 'submit')) {
      const form = this.el.closest('form');
      if (form) {
        await this.driver.submitForm(form);
      }
    }
  }

  async selectOptionByLabel(label: string): Promise<boolean> {
    const options = this.el.options;
    if (!options) {
      return false;
    }
    const target = label.trim().toLowerCase();
    for (let i = 0; i < options.length; i += 1) {
      const opt = options[i];
      if (!opt) {
        continue;
      }
      const text = (opt.textContent ?? '').trim().toLowerCase();
      if (text === target || opt.value.trim().toLowerCase() === target) {
        opt.selected = true;
        this.el.value = opt.value;
        return true;
      }
    }
    return false;
  }

  async getOptions(): Promise<PageOption[]> {
    const options = this.el.options;
    if (!options) {
      return [];
    }
    const result: PageOption[] = [];
    for (let i = 0; i < options.length; i += 1) {
      const opt = options[i];
      if (opt) {
        result.push({ value: opt.value, label: (opt.textContent ?? '').trim() });
      }
    }
    return result;
  }

  async setInputFiles(filePaths: string | string[]): Promise<void> {
    const list = Array.isArray(filePaths) ? filePaths : [filePaths];
    this.attachedFiles.length = 0;
    this.attachedFiles.push(...list);
    this.el.setAttribute('data-uploaded-files', list.join(','));
  }

  async getLabelText(): Promise<string> {
    const id = this.el.id;
    if (id) {
      const labelEl = this.el.ownerDocument.querySelector(`label[for="${id}"]`);
      if (labelEl?.textContent) {
        return labelEl.textContent.replace(/\s+/g, ' ').trim();
      }
    }
    const parentLabel = this.el.closest('label');
    if (parentLabel?.textContent) {
      return parentLabel.textContent.replace(/\s+/g, ' ').trim();
    }
    const aria = this.el.getAttribute('aria-label');
    if (aria) {
      return aria.trim();
    }
    return (this.el.getAttribute('placeholder') ?? '').trim();
  }

  async getValue(): Promise<string> {
    return this.el.value ?? '';
  }
}

/**
 * Offline DOM PageDriver backed by happy-dom.
 * Replays local HTML fixtures without Chromium or network access.
 */
export class FixturePageDriver implements PageDriver {
  private window: Window;
  private currentUrl = 'about:blank';
  private currentFilePath: string | null = null;
  private readonly fixtureMap: Record<string, string>;

  constructor(options: FixtureDriverOptions = {}) {
    this.fixtureMap = options.fixtureMap ?? {};
    this.window = new Window({ url: 'https://localhost/' });
  }

  url(): string {
    return this.currentUrl;
  }

  async goto(targetUrl: string): Promise<{ status: number }> {
    const mappedPath = this.fixtureMap[targetUrl];
    let filePath: string;

    if (mappedPath) {
      filePath = resolve(mappedPath);
    } else if (targetUrl.startsWith('file://')) {
      filePath = fileURLToPath(targetUrl);
    } else {
      throw new Error(
        `Offline FixturePageDriver has no fixture mapped for URL: ${targetUrl}`,
      );
    }

    if (!existsSync(filePath)) {
      this.currentUrl = targetUrl;
      this.currentFilePath = null;
      this.loadHtml('<html><body><h1>404 - Job not found</h1></body></html>', targetUrl);
      return { status: 404 };
    }

    const html = readFileSync(filePath, 'utf-8');
    this.currentUrl = targetUrl;
    this.currentFilePath = filePath;
    this.loadHtml(html, targetUrl);

    const statusAttr =
      this.window.document.documentElement.getAttribute('data-http-status') ??
      this.window.document.body?.getAttribute('data-http-status');
    const status = statusAttr ? Number.parseInt(statusAttr, 10) : 200;
    return { status: Number.isFinite(status) ? status : 200 };
  }

  private loadHtml(html: string, urlForWindow: string): void {
    this.window.close();
    const safeUrl = urlForWindow.startsWith('http') ? urlForWindow : 'https://fixture.example.test/';
    this.window = new Window({ url: safeUrl });
    this.window.document.write(html);
    this.window.document.close();
  }

  async submitForm(form: DomElementLike): Promise<void> {
    const action = form.getAttribute('action');
    const validationTarget = form.getAttribute('data-validation-target');

    // Check HTML5 required inputs inside the form.
    const requiredInputs = Array.from(form.querySelectorAll('input[required], textarea[required], select[required]'));
    const missingRequired = requiredInputs.filter((input) => {
      const type = (input.getAttribute('type') ?? 'text').toLowerCase();
      if (type === 'checkbox') {
        return !input.checked;
      }
      if (type === 'file') {
        return !(input.getAttribute('data-uploaded-files') ?? '').trim();
      }
      return !(input.value ?? '').trim();
    });

    if (missingRequired.length > 0 && validationTarget && this.currentFilePath) {
      const nextFile = resolve(dirname(this.currentFilePath), validationTarget);
      await this.loadLocalFile(nextFile);
      return;
    }

    if (action && this.currentFilePath) {
      const nextFile = resolve(dirname(this.currentFilePath), action);
      await this.loadLocalFile(nextFile);
    }
  }

  private async loadLocalFile(filePath: string): Promise<void> {
    const html = readFileSync(filePath, 'utf-8');
    this.currentFilePath = filePath;
    this.loadHtml(html, this.currentUrl);
  }

  async title(): Promise<string> {
    return this.window.document.title;
  }

  async bodyText(): Promise<string> {
    return (this.window.document.body?.textContent ?? '').replace(/\s+/g, ' ').trim();
  }

  async querySelector(selector: string): Promise<PageElement | null> {
    const found = this.window.document.querySelector(selector) as unknown as DomElementLike | null;
    return found ? new FixtureElement(found, this) : null;
  }

  async querySelectorAll(selector: string): Promise<PageElement[]> {
    const list = this.window.document.querySelectorAll(selector);
    const out: PageElement[] = [];
    for (let i = 0; i < list.length; i += 1) {
      const item = list[i] as unknown as DomElementLike | undefined;
      if (item) {
        out.push(new FixtureElement(item, this));
      }
    }
    return out;
  }

  async waitForSettlement(): Promise<void> {
    // Synchronous DOM in offline fixture mode.
  }

  close(): void {
    this.window.close();
  }
}
