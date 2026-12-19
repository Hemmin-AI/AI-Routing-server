export interface DisplaySettings {
  display_currency: string;
  currency_symbol: string;
  exchange_rate_mode: string;
  effective_exchange_rate: string;
  timezone: string;
}

const CURRENCY_SYMBOLS: Record<string, string> = {
  USD: '$',
  KRW: '₩',
  JPY: '¥',
  EUR: '€',
};

export function nanoUSDToUSD(nanoUSD: number): number {
  return (nanoUSD || 0) / 1_000_000_000;
}

export function usdToNanoUSD(usd: number): number {
  if (!Number.isFinite(usd)) return 0;
  return Math.round(usd * 1_000_000_000);
}

export function formatCost(nanoUSD: number, display?: DisplaySettings): string {
  const usd = nanoUSDToUSD(nanoUSD);
  const currency = display?.display_currency || 'USD';
  const rate = parseFloat(display?.effective_exchange_rate || '1') || 1;
  const symbol = display?.currency_symbol || CURRENCY_SYMBOLS[currency] || '$';

  if (currency === 'USD') {
    return formatUSDCompact(usd);
  }

  const converted = usd * rate;
  const decimals = currency === 'KRW' || currency === 'JPY' ? 0 : 2;
  const convertedStr = `${symbol}${converted.toLocaleString(undefined, {
    minimumFractionDigits: decimals,
    maximumFractionDigits: decimals,
  })}`;
  return `${convertedStr} (${formatUSDCompact(usd)})`;
}

function formatUSDCompact(usd: number): string {
  const abs = Math.abs(usd);
  if (abs === 0) return '$0.00';
  if (abs < 0.01) {
    const fixed = abs.toFixed(6).replace(/0+$/, '').replace(/\.$/, '');
    return `${usd < 0 ? '-' : ''}$${fixed}`;
  }
  return `${usd < 0 ? '-' : ''}$${abs.toLocaleString(undefined, {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  })}`;
}

export function formatMTokToUSDInput(nanoUSDPerMTok: number): string {
  return ((nanoUSDPerMTok || 0) / 1_000_000_000).toString();
}

export function parseUSDInputToMTokNano(usdStr: string): number {
  const v = parseFloat(usdStr);
  if (!Number.isFinite(v) || v < 0) return 0;
  return Math.round(v * 1_000_000_000);
}
