import { AddressField } from './TaiwanAddress';
import { PromotionCalculator } from './PromotionCalculator';
import type { ComponentType } from 'react';

/**
 * Custom components that pages built in Go (PageNode) can reference by name, e.g.:
 *
 *   import { StockBadge } from './components/StockBadge';
 *   export const components = { StockBadge };
 */
// biome-ignore lint/suspicious/noExplicitAny: custom components define their own props
export const components: Record<string, ComponentType<any>> = {};

// Custom form fields and grid displays. Opt an editor in explicitly with
// { component: MyField, inlineEditable: true }.
type AppOptions = Parameters<typeof import('@brume-ui/brume-inertia').createBrumeApp>[0];
export const fields: NonNullable<AppOptions['fields']> = { TaiwanAddress: { component: AddressField }, PromotionCalculator: { component: PromotionCalculator } };
export const displays: NonNullable<AppOptions['displays']> = {};
