import type { Page } from '../web/page';
import { escape } from './escape.js';
export const html = (p: Page) => escape(p.title);
