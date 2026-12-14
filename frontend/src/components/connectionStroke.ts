import { edgeColor, type Theme } from '../stores/themeStore';
import type { Point } from './edgeFlow';

/** Draw a VIBES connection using its visibility, throughput, and host degree. */
export function drawConnectionStroke(
  ctx: CanvasRenderingContext2D,
  source: Point,
  target: Point,
  control: Point,
  edge: { protocol?: string; alpha: number; weight: number; thickness?: number },
  degree: number,
  theme: Theme,
): void {
  const protocol = edge.protocol?.toLowerCase() ?? '';
  const degreeAlpha = Math.max(0.5, Math.min(1, Math.sqrt(24 / degree)));
  const weightBoost = Math.max(0.75, Math.min(1.4, Math.sqrt(edge.weight)));
  const edgeAlpha = Math.min(1, edge.alpha * degreeAlpha * weightBoost);
  const baseWidth = edge.thickness ?? Math.max(1, Math.min(4, 1 + Math.log1p(edge.weight)));
  const weightedWidth = Math.min(18, baseWidth * Math.max(0.85, Math.min(1.25, weightBoost)));

  ctx.strokeStyle = edgeColor(protocol, edgeAlpha, theme);
  ctx.lineWidth = protocol === 'icmp' ? Math.max(1, weightedWidth - 0.75) : weightedWidth;
  ctx.beginPath();
  ctx.moveTo(source.x, source.y);
  ctx.quadraticCurveTo(control.x, control.y, target.x, target.y);
  ctx.stroke();
}
