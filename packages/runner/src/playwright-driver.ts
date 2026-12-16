import type { ElementHandle, Page } from 'playwright-core';
import type { PageDriver, PageElement, PageOption } from '@applypilot/core';

class PlaywrightElement implements PageElement {
  constructor(private readonly handle: ElementHandle<SVGElement | HTMLElement>) {}

  async tagName(): Promise<string> {
    return this.handle.evaluate((el) => el.tagName);
  }

  async getAttribute(name: string): Promise<string | null> {
    return this.handle.getAttribute(name);
  }

  async textContent(): Promise<string> {
    return (await this.handle.textContent()) ?? '';
  }

  async isVisible(): Promise<boolean> {
    return this.handle.isVisible();
  }

  async isDisabled(): Promise<boolean> {
    return this.handle.isDisabled();
  }

  async fill(value: string): Promise<void> {
    await this.handle.fill(value);
  }

  async check(): Promise<void> {
    await this.handle.check();
  }

  async click(): Promise<void> {
    await this.handle.click();
  }

  async selectOptionByLabel(label: string): Promise<boolean> {
    try {
      const selected = await this.handle.selectOption({ label });
      return selected.length > 0;
    } catch {
      return false;
    }
  }

  async getOptions(): Promise<PageOption[]> {
    return this.handle.evaluate((el) => {
      if (!(el instanceof HTMLSelectElement)) {
        return [];
      }
      return Array.from(el.options).map((opt) => ({
        value: opt.value,
        label: (opt.textContent ?? '').trim(),
      }));
    });
  }

  async setInputFiles(filePaths: string | string[]): Promise<void> {
    await this.handle.setInputFiles(filePaths);
  }

  async getLabelText(): Promise<string> {
    return this.handle.evaluate((el) => {
      const id = el.getAttribute('id');
      if (id) {
        const label = document.querySelector(`label[for="${CSS.escape(id)}"]`);
        if (label?.textContent) {
          return label.textContent.replace(/\s+/g, ' ').trim();
        }
      }
      const parentLabel = el.closest('label');
      if (parentLabel?.textContent) {
        return parentLabel.textContent.replace(/\s+/g, ' ').trim();
      }
      return (el.getAttribute('aria-label') ?? el.getAttribute('placeholder') ?? '').trim();
    });
  }

  async getValue(): Promise<string> {
    return this.handle.inputValue().catch(() => '');
  }
}

/**
 * Live Playwright PageDriver wrapping a playwright-core Page instance.
 */
export class PlaywrightPageDriver implements PageDriver {
  constructor(private readonly page: Page) {}

  url(): string {
    return this.page.url();
  }

  async goto(url: string): Promise<{ status: number }> {
    const response = await this.page.goto(url, { waitUntil: 'domcontentloaded' });
    return { status: response?.status() ?? 200 };
  }

  async title(): Promise<string> {
    return this.page.title();
  }

  async bodyText(): Promise<string> {
    return (await this.page.textContent('body')) ?? '';
  }

  async querySelector(selector: string): Promise<PageElement | null> {
    const handle = await this.page.$(selector);
    return handle ? new PlaywrightElement(handle) : null;
  }

  async querySelectorAll(selector: string): Promise<PageElement[]> {
    const handles = await this.page.$$(selector);
    return handles.map((h) => new PlaywrightElement(h));
  }

  async waitForSettlement(timeoutMs = 5000): Promise<void> {
    await this.page.waitForLoadState('networkidle', { timeout: timeoutMs }).catch(() => undefined);
  }
}
