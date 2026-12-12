import type { NetworkIdentity } from './networkIdentity';
import { getGeo } from '../utils/geoLookup';

/**
 * Default grouping for an external cloud reached by a streamed ThousandEyes
 * test: one galaxy per cloud (AWS, Azure, GCP), otherwise one galaxy per
 * autonomous system. The local galaxy's edge, measured in hops from the
 * target, is not applied here. Venue groups are left untouched.
 */

export type Cloud = 'aws' | 'azure' | 'gcp';

export type Galaxy = {
  readonly groupKey: string;
  readonly label: string;
  readonly cloud: Cloud | null;
};

const AWS_ASNS = new Set([7224, 8987, 9059, 10124, 14618, 16509, 19047, 38895]);
const AZURE_ASNS = new Set([6584, 8068, 8069, 8070, 8071, 8075, 12076, 35106]);
const GCP_ASNS = new Set([15169, 19527, 36040, 36492, 43515, 45566, 139190, 396982]);

const CLOUD_LABEL: Record<Cloud, string> = {
  aws: 'AWS',
  azure: 'Azure',
  gcp: 'GCP',
};

export function galaxyForTarget(input: { asn?: string; asName?: string; host?: string }): Galaxy | null {
  const cloud = cloudOf(input);
  if (cloud) {
    return { groupKey: `galaxy:${cloud}`, label: CLOUD_LABEL[cloud], cloud };
  }
  const asn = normalizeAsn(input.asn);
  if (!asn) return null;
  const name = input.asName?.trim();
  return {
    groupKey: `galaxy:as:${asn}`,
    label: name ? `${asn} ${name}` : asn,
    cloud: null,
  };
}

export function galaxyForAddress(ip: string): Galaxy | null {
  const geo = getGeo(ip);
  if (!geo) return null;
  return galaxyForTarget({ asn: geo.asn, asName: geo.asName });
}

export function clusterKeyFor(node: { id: string; networkIdentity: NetworkIdentity }): string {
  if (node.networkIdentity.kind === 'unmapped') {
    const galaxy = galaxyForAddress(node.id);
    if (galaxy) return galaxy.groupKey;
  }
  return node.networkIdentity.groupKey;
}

function cloudOf(input: { asn?: string; asName?: string; host?: string }): Cloud | null {
  const host = input.host?.trim().toLowerCase() ?? '';
  if (hostMatches(host, ['.amazonaws.com', '.cloudfront.net', '.amazon.com'])) return 'aws';
  if (hostMatches(host, ['.azure.com', '.azurewebsites.net', '.windows.net', '.microsoft.com'])) return 'azure';
  if (hostMatches(host, ['.googleapis.com', '.googleusercontent.com', '.1e100.net', '.google.com', '.gcp.gvt2.com'])) return 'gcp';

  const asn = asnNumber(input.asn);
  if (asn !== null) {
    if (AWS_ASNS.has(asn)) return 'aws';
    if (AZURE_ASNS.has(asn)) return 'azure';
    if (GCP_ASNS.has(asn)) return 'gcp';
  }

  const name = input.asName?.toLowerCase() ?? '';
  if (/\b(amazon|aws)\b/.test(name)) return 'aws';
  if (/\b(microsoft|azure)\b/.test(name)) return 'azure';
  if (/\b(google cloud|gcp|google)\b/.test(name)) return 'gcp';
  return null;
}

function hostMatches(host: string, suffixes: readonly string[]): boolean {
  return suffixes.some(suffix => host === suffix.slice(1) || host.endsWith(suffix));
}

function normalizeAsn(value: string | undefined): string | null {
  const number = asnNumber(value);
  return number === null ? null : `AS${number}`;
}

function asnNumber(value: string | undefined): number | null {
  const match = /^(?:AS)?(\d+)$/i.exec(value?.trim() ?? '');
  if (!match) return null;
  const number = Number(match[1]);
  return Number.isSafeInteger(number) && number > 0 ? number : null;
}
