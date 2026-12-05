import type { NetworkIdentity } from '../network/networkIdentity';

/**
 * Coarse subnet for hosts the sensor did not name (HOPE's original grouping):
 * 10.B, 172.B, 192.168.C, else the first octet for public addresses.
 */
export function subnetGroup(ip: string): string {
  const parts = ip.split('.').map(Number);
  if (parts.length === 4 && parts.every(p => Number.isInteger(p) && p >= 0 && p <= 255)) {
    const [a, b, c] = parts;
    if (a === 10) return `10.${b}`;
    if (a === 172) return `172.${b}`;
    if (a === 192 && b === 168) return `192.168.${c}`;
    return `${a}`;
  }
  return ip.slice(0, 3);
}

/**
 * Layout territory for a node: the sensor's network group when it has one,
 * otherwise its subnet, so unnamed data (no enrichment, live capture, pcap)
 * spreads into readable clusters instead of one blob.
 */
export function layoutGroupKey(identity: NetworkIdentity, ip: string): string {
  return identity.kind === 'unmapped' ? `subnet:${subnetGroup(ip)}` : identity.groupKey;
}
