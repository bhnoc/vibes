export type CoreShape = 'hexagon' | 'square' | 'diamond' | 'triangle' | 'inverted_triangle' | 'dot' | 'star';

export interface Projectile {
  readonly id: string;
  readonly edgeKey: string;
  readonly sourceId: string;
  readonly targetId: string;
  readonly color: string;
  readonly shape: CoreShape;
  readonly radius: number;
  readonly duration: number; // in seconds
  readonly startTime: number; // performance.now() timestamp
  readonly origBytes: number;
  readonly respBytes: number;
}

/**
 * Service name for a packet: the Zeek service when the source has one (S3 conn
 * logs), else a guess from well-known ports (live / pcap capture has no service
 * field), else the protocol.
 */
export function packetService(service: string | undefined, srcPort?: number, dstPort?: number, protocol?: string): string | undefined {
  if (service) return service;
  const byPort: Record<number, string> = { 53: 'dns', 443: 'ssl', 8443: 'ssl', 22: 'ssh', 80: 'http', 8080: 'http', 25: 'smtp', 587: 'smtp' };
  return (dstPort !== undefined && byPort[dstPort]) || (srcPort !== undefined && byPort[srcPort]) || protocol;
}

export function serviceToCoreShape(service?: string): CoreShape {
  const normalized = service?.toLowerCase().trim() ?? '';
  if (!normalized) return 'dot';
  if (normalized.includes('dns')) return 'hexagon';
  if (normalized.includes('http') || normalized.includes('web')) return 'square';
  if (normalized.includes('ssl') || normalized.includes('tls')) return 'diamond';
  if (normalized.includes('ssh')) return 'triangle';
  if (normalized.includes('smtp') || normalized.includes('mail')) return 'inverted_triangle';
  if (normalized === 'unknown' || normalized === '-') return 'dot';
  return 'star';
}

export function durationToTravelTime(durationSec?: number): number {
  if (typeof durationSec !== 'number' || isNaN(durationSec) || durationSec <= 0) {
    return 1.2; // default unset duration travel time
  }
  // Prototype pulse rate: 0.17 / clamp(duration, 0.012, 30). A short Zeek
  // duration (DNS) gives a high rate and a quick flight; a long session drifts.
  const clamped = Math.max(0.012, Math.min(30, durationSec));
  const rate = 0.17 / clamped;
  const travelSeconds = 3.2 / (1 + rate * 4);
  return Math.max(0.4, Math.min(3.0, travelSeconds));
}

export function computeProjectiles(
  current: readonly Projectile[],
  incoming: readonly Projectile[],
  maxPerEdge: number = 8,
  maxGlobal: number = 400,
): Projectile[] {
  const merged = [...current, ...incoming];
  const byEdge = new Map<string, Projectile[]>();

  for (const p of merged) {
    const list = byEdge.get(p.edgeKey) ?? [];
    list.push(p);
    byEdge.set(p.edgeKey, list);
  }

  const pruned: Projectile[] = [];
  for (const list of byEdge.values()) {
    // Sort ascending by startTime (oldest first)
    list.sort((a, b) => a.startTime - b.startTime);
    const kept = list.slice(-maxPerEdge);
    pruned.push(...kept);
  }

  // Global cap check
  pruned.sort((a, b) => a.startTime - b.startTime);
  if (pruned.length > maxGlobal) {
    return pruned.slice(-maxGlobal);
  }
  return pruned;
}

export function drawCoreShape(
  ctx: CanvasRenderingContext2D,
  shape: CoreShape,
  x: number,
  y: number,
  r: number,
  fillStyle: string,
  strokeStyle: string,
) {
  ctx.save();
  ctx.fillStyle = fillStyle;
  ctx.strokeStyle = strokeStyle;
  ctx.lineWidth = 1.5;

  switch (shape) {
    case 'hexagon': {
      ctx.beginPath();
      for (let i = 0; i < 6; i++) {
        const angle = (Math.PI / 3) * i;
        const hx = x + r * Math.cos(angle);
        const hy = y + r * Math.sin(angle);
        if (i === 0) ctx.moveTo(hx, hy);
        else ctx.lineTo(hx, hy);
      }
      ctx.closePath();
      ctx.fill();
      ctx.stroke();
      break;
    }
    case 'square': {
      ctx.beginPath();
      ctx.rect(x - r * 0.86, y - r * 0.86, r * 1.72, r * 1.72);
      ctx.fill();
      ctx.stroke();
      break;
    }
    case 'diamond': {
      ctx.beginPath();
      ctx.moveTo(x, y - r * 1.2);
      ctx.lineTo(x + r * 1.2, y);
      ctx.lineTo(x, y + r * 1.2);
      ctx.lineTo(x - r * 1.2, y);
      ctx.closePath();
      ctx.fill();
      ctx.stroke();
      break;
    }
    case 'triangle': {
      ctx.beginPath();
      ctx.moveTo(x, y - r * 1.3);
      ctx.lineTo(x + r * 1.1, y + r * 0.9);
      ctx.lineTo(x - r * 1.1, y + r * 0.9);
      ctx.closePath();
      ctx.fill();
      ctx.stroke();
      break;
    }
    case 'inverted_triangle': {
      ctx.beginPath();
      ctx.moveTo(x, y + r * 1.3);
      ctx.lineTo(x + r * 1.1, y - r * 0.9);
      ctx.lineTo(x - r * 1.1, y - r * 0.9);
      ctx.closePath();
      ctx.fill();
      ctx.stroke();
      break;
    }
    case 'star': {
      ctx.beginPath();
      const spikes = 5;
      let rot = (Math.PI / 2) * 3;
      let cx = x;
      let cy = y;
      let outerRadius = r * 1.2;
      let innerRadius = r * 0.5;
      let step = Math.PI / spikes;

      ctx.moveTo(cx, cy - outerRadius);
      for (let i = 0; i < spikes; i++) {
        cx = x + Math.cos(rot) * outerRadius;
        cy = y + Math.sin(rot) * outerRadius;
        ctx.lineTo(cx, cy);
        rot += step;

        cx = x + Math.cos(rot) * innerRadius;
        cy = y + Math.sin(rot) * innerRadius;
        ctx.lineTo(cx, cy);
        rot += step;
      }
      ctx.lineTo(x, y - outerRadius);
      ctx.closePath();
      ctx.fill();
      ctx.stroke();
      break;
    }
    case 'dot':
    default: {
      ctx.beginPath();
      ctx.arc(x, y, r, 0, Math.PI * 2);
      ctx.fill();
      ctx.stroke();
      break;
    }
  }
  ctx.restore();
}

export interface ProjectilePalette {
  readonly core: string;
  readonly haloInner: string;
  readonly haloMid: string;
}

/**
 * Bright core and glow colours from a node colour. Node colours for
 * infrastructure and unmapped hosts are dark greys (~20% lightness), which
 * vanish as a glow on the black canvas, so lightness is lifted the way the
 * pewpewzeek prototype lifts it (core ~+28, halo ~+8 to +26) while keeping hue.
 */
export function projectilePalette(color: string): ProjectilePalette {
  const match = /^hsla?\(\s*([\d.]+)\s*,\s*([\d.]+)%\s*,\s*([\d.]+)%/.exec(color);
  if (!match) {
    return { core: color, haloInner: color, haloMid: 'rgba(0,0,0,0)' };
  }
  const [hue, saturation, lightness] = [Number(match[1]), Number(match[2]), Number(match[3])];
  const coreLight = Math.min(94, Math.max(72, lightness + 28));
  const haloLight = Math.min(86, Math.max(60, lightness + 14));
  const coreSat = saturation === 0 ? 0 : Math.min(98, saturation + 8);
  return {
    core: `hsla(${hue}, ${coreSat}%, ${coreLight}%, 0.95)`,
    haloInner: `hsla(${hue}, ${saturation}%, ${haloLight}%, 0.8)`,
    haloMid: `hsla(${hue}, ${saturation}%, ${haloLight}%, 0.3)`,
  };
}

// Traffic ingestion owns shot creation. Renderers subscribe to the same event.
const shotListeners = new Set<(shot: Projectile) => void>();
export function subscribeProjectiles(listener: (shot: Projectile) => void): () => void {
  shotListeners.add(listener);
  return () => { shotListeners.delete(listener); };
}
export function spawnProjectile(shot: Projectile): void {
  for (const listener of shotListeners) listener(shot);
}

export function drawProjectile(ctx: CanvasRenderingContext2D, shot: Projectile, px: number, py: number, px1: number): void {
  // Glow halo radius from log1p(orig_bytes + resp_bytes)
  const totalBytes = shot.origBytes + shot.respBytes;
  const haloRadius = Math.max(6, Math.min(24, 3 + Math.log1p(totalBytes) * 1.5)) * px1;
  const coreRadius = Math.max(2.5, Math.min(7, 2 + Math.log1p(totalBytes) * 0.35)) * px1;

  // Radial gradient halo, lifted so dark infrastructure greys still glow
  const palette = projectilePalette(shot.color);
  const gradient = ctx.createRadialGradient(px, py, 0, px, py, haloRadius);
  gradient.addColorStop(0, palette.haloInner);
  gradient.addColorStop(0.36, palette.haloMid);
  gradient.addColorStop(1, 'rgba(0,0,0,0)');

  ctx.fillStyle = gradient;
  ctx.beginPath();
  ctx.arc(px, py, haloRadius, 0, Math.PI * 2);
  ctx.fill();

  // Core shape
  drawCoreShape(ctx, shot.shape, px, py, coreRadius, palette.core, palette.core);
}
