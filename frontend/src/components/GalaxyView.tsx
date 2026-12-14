/** @jsxRuntime classic */
/** @jsx jsx */
import React, { useEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import * as THREE from 'three';
import { computeProjectiles, drawProjectile, subscribeProjectiles, type Projectile } from './projectiles';
import { edgeControlPoint, pointOnEdge, type Point } from './edgeFlow';
import { drawConnectionStroke } from './connectionStroke';
import { geoAsn, UNKNOWN_WAN_GROUP } from '../network/trafficGalaxies';
import { getGeo, isExternalIPv4 } from '../utils/geoLookup';
import { syncGalaxyAngles } from './galaxyRing';
import { useSettingsStore } from '../stores/settingsStore';
import { useNetworkStore, type Connection } from '../stores/networkStore';
import { usePhysicsStore } from '../stores/physicsStore';
import { useThemeStore } from '../stores/themeStore';
import { calculateRelativeEdgeWidth } from '../utils/messageUtils';

// JSX factory for this file. Drops the dev transform's bookkeeping props.
function jsx(type: React.ElementType, props: Record<string, unknown> | null, ...children: ReactNode[]): JSX.Element {
  if (!props) return React.createElement(type, null, ...children);
  const next: Record<string, unknown> = {};
  for (const key of Object.keys(props)) {
    if (key === '__self' || key === '__source') continue;
    next[key] = props[key];
  }
  return React.createElement(type, next, ...children);
}

export type GalaxyViewGroup = {
  id: string;
  label: string;
  networks: string[];
  addresses: string[];
  measurement: number | null;
  measurementName: 'delay' | 'jitter' | 'loss';
  color: string | null; // css hsl, or null for the ordinary neutral color #8b93a7
  bgpPaths: { path: string; prefix: string | null; monitor: string | null }[];
};

export type GalaxyDetail = 'far' | 'middle' | 'close';

export type ScreenLabel = {
  kind: string;
  x: number;
  y: number;
  width: number;
  height: number;
};

type LabelKind = 'group' | 'measurement' | 'address' | 'network' | 'bgp' | 'prefix' | 'monitor';

type LabelItem = {
  kind: LabelKind;
  text: string;
};

const LOCAL_COLOR = '#5c6b7a';
const NEUTRAL_COLOR = '#8b93a7';
const RING_RADIUS = 18;
const ORBIT_RADIANS_PER_SECOND = 0.055;
const LABEL_HEIGHT = 20;

const HSL_COLOR = /^hsla?\(\s*[+-]?(?:\d+(?:\.\d+)?|\.\d+)\s*,\s*(?:\d+(?:\.\d+)?|\.\d+)%\s*,\s*(?:\d+(?:\.\d+)?|\.\d+)%\s*(?:,\s*(?:\d+(?:\.\d+)?|\.\d+)\s*)?\)$/i;
const HEX_COLOR = /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i;

export function sphereColor(group: GalaxyViewGroup): string {
  const value = group.color?.trim() ?? '';
  if (HSL_COLOR.test(value) || HEX_COLOR.test(value)) return value;
  return NEUTRAL_COLOR;
}

function formatMeasurement(group: GalaxyViewGroup): string | null {
  if (group.measurement === null) return null;
  if (group.measurementName === 'loss') return `${group.measurement}%`;
  return `${group.measurement} ms`;
}

function labelItems(group: GalaxyViewGroup, detail: GalaxyDetail): LabelItem[] {
  const items: LabelItem[] = [{ kind: 'group', text: group.label }];
  if (detail === 'far') return items;
  const measurement = formatMeasurement(group);
  if (measurement) items.push({ kind: 'measurement', text: measurement });
  if (detail === 'middle') return items;
  for (const address of group.addresses) items.push({ kind: 'address', text: address });
  for (const network of group.networks) items.push({ kind: 'network', text: network });
  for (const entry of group.bgpPaths) {
    items.push({ kind: 'bgp', text: `bgp ${entry.path}` });
    if (entry.prefix) items.push({ kind: 'prefix', text: entry.prefix });
    if (entry.monitor) items.push({ kind: 'monitor', text: entry.monitor });
  }
  return items;
}

export function labelsFor(group: GalaxyViewGroup, detail: GalaxyDetail): string[] {
  return labelItems(group, detail)
    .filter(item => item.kind !== 'prefix' && item.kind !== 'monitor')
    .map(item => item.text);
}

export function overlaps(
  a: Pick<ScreenLabel, 'x' | 'y' | 'width' | 'height'>,
  b: Pick<ScreenLabel, 'x' | 'y' | 'width' | 'height'>,
): boolean {
  return a.x < b.x + b.width && a.x + a.width > b.x && a.y < b.y + b.height && a.y + a.height > b.y;
}

export function dropOverlapping<T extends ScreenLabel>(labels: readonly T[]): T[] {
  const groupBoxes = labels.filter(label => label.kind === 'group');
  return labels.filter(label => {
    if (label.kind === 'group') return true;
    if (label.kind !== 'address' && label.kind !== 'network') return true;
    return !groupBoxes.some(group => overlaps(label, group));
  });
}

function webglUnavailable(): boolean {
  return typeof document === 'undefined' || typeof HTMLCanvasElement === 'undefined';
}

function addressOffset(index: number, count: number): THREE.Vector3 {
  if (count <= 1) return new THREE.Vector3(0.55, 0.28, 0.22);
  const y = 1 - (index / (count - 1)) * 2;
  const ring = Math.sqrt(Math.max(0, 1 - y * y));
  const theta = index * Math.PI * (3 - Math.sqrt(5));
  return new THREE.Vector3(Math.cos(theta) * ring, y, Math.sin(theta) * ring).multiplyScalar(0.85);
}

function labelWidth(text: string, kind: string): number {
  const perChar = kind === 'group' ? 8.2 : 7.1;
  const extra = kind === 'group' ? 22 : 8;
  return Math.ceil(text.length * perChar + extra);
}

function DetailPanel({ group }: { group: GalaxyViewGroup }) {
  const measurement = formatMeasurement(group);
  const listStyle: CSSProperties = { margin: '8px 0 0', paddingLeft: 18 };
  return (
    <aside
      onClick={event => event.stopPropagation()}
      style={{
        position: 'absolute',
        top: 12,
        right: 12,
        zIndex: 3,
        width: 280,
        maxHeight: 'calc(100% - 24px)',
        overflow: 'auto',
        padding: '12px 14px',
        borderRadius: 10,
        background: 'rgba(10, 14, 20, 0.92)',
        color: '#e7eef7',
        border: '1px solid rgba(255,255,255,0.14)',
        font: '13px/1.45 ui-sans-serif, system-ui, sans-serif',
        overflowWrap: 'anywhere',
      }}
    >
      <h2 style={{ margin: 0, fontSize: 16 }}>{group.label}</h2>
      {measurement ? <p style={{ margin: '6px 0 0' }}>{measurement}</p> : null}
      <p style={{ margin: '6px 0 0' }}>{sphereColor(group)}</p>
      {group.addresses.length > 0 ? (
        <ul style={listStyle}>
          {group.addresses.map((address, index) => (
            <li key={`address-${index}`}>{address}</li>
          ))}
        </ul>
      ) : null}
      {group.networks.length > 0 ? (
        <ul style={listStyle}>
          {group.networks.map((network, index) => (
            <li key={`network-${index}`}>{network}</li>
          ))}
        </ul>
      ) : null}
      {group.bgpPaths.length > 0 ? (
        <ul style={listStyle}>
          {group.bgpPaths.map((entry, index) => (
            <li key={`bgp-${index}`}>
              <div>{entry.path}</div>
              {entry.prefix ? <div>{entry.prefix}</div> : null}
              {entry.monitor ? <div>{entry.monitor}</div> : null}
            </li>
          ))}
        </ul>
      ) : null}
    </aside>
  );
}

export function GalaxyView(props: {
  groups: GalaxyViewGroup[];
  detail: GalaxyDetail;
  selectedId: string | null;
  onSelect: (id: string | null) => void;
  onCameraDistance?: (distance: number) => void;
}): JSX.Element {
  const { groups, detail, selectedId, onSelect } = props;
  const wrapRef = useRef<HTMLElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const trafficRef = useRef<HTMLCanvasElement>(null);
  const labelsRef = useRef<HTMLDivElement>(null);
  const onSelectRef = useRef(onSelect);
  const onCameraDistanceRef = useRef(props.onCameraDistance);
  const selectedIdRef = useRef(selectedId);
  const groupsRef = useRef(groups);
  const detailRef = useRef(detail);
  onSelectRef.current = onSelect;
  onCameraDistanceRef.current = props.onCameraDistance;
  selectedIdRef.current = selectedId;
  groupsRef.current = groups;
  detailRef.current = detail;

  const [unavailable, setUnavailable] = useState(webglUnavailable);
  const selected = groups.find(group => group.id === selectedId) ?? null;

  useEffect(() => {
    if (unavailable) return undefined;
    const canvas = canvasRef.current;
    const wrap = wrapRef.current;
    const labelRoot = labelsRef.current;
    const trafficCanvas = trafficRef.current;
    const traffic = trafficCanvas?.getContext('2d');
    if (!canvas || !wrap || !labelRoot || !trafficCanvas || !traffic) return undefined;

    let renderer: THREE.WebGLRenderer | null = null;
    let frame = 0;
    let observer: ResizeObserver | null = null;
    const trash: Array<{ dispose: () => void }> = [];
    let onPointerMove: ((event: PointerEvent) => void) | null = null;
    let onClick: ((event: MouseEvent) => void) | null = null;
    let onWheel: ((event: WheelEvent) => void) | null = null;

    let unsubscribeShots: (() => void) | undefined;
    const touchListeners = new AbortController();
    const cleanup = () => {
      unsubscribeShots?.();
      touchListeners.abort();
      cancelAnimationFrame(frame);
      observer?.disconnect();
      if (onPointerMove) canvas.removeEventListener('pointermove', onPointerMove);
      if (onClick) canvas.removeEventListener('click', onClick);
      if (onWheel) canvas.removeEventListener('wheel', onWheel);
      for (const item of trash) item.dispose();
      renderer?.dispose();
    };

    try {
      if (typeof canvas.getContext !== 'function') {
        throw new Error('WebGL context unavailable');
      }
      renderer = new THREE.WebGLRenderer({ canvas, antialias: true, alpha: false });
      renderer.outputColorSpace = THREE.SRGBColorSpace;
      renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));

      const scene = new THREE.Scene();
      scene.background = new THREE.Color('#0c1118');
      const camera = new THREE.PerspectiveCamera(42, 1, 0.1, 400);
      const cameraOffset = new THREE.Vector3(0, 22, 40);
      const cameraTarget = new THREE.Vector3();
      let focusedId: string | null = null;
      let orbitPhase = 0;
      camera.position.copy(cameraOffset);
      camera.lookAt(0, 0, 0);

      scene.add(new THREE.AmbientLight('#d5deea', 0.72));
      const key = new THREE.DirectionalLight('#ffffff', 1.05);
      key.position.set(10, 18, 12);
      scene.add(key);

      const rig = new THREE.Group();
      scene.add(rig);

      const localGeometry = new THREE.SphereGeometry(1.6, 32, 24);
      const localMaterial = new THREE.MeshStandardMaterial({
        color: LOCAL_COLOR,
        roughness: 0.62,
        metalness: 0.04,
      });
      trash.push(localGeometry, localMaterial);
      scene.add(new THREE.Mesh(localGeometry, localMaterial));

      const ringPoints = new THREE.EllipseCurve(0, 0, RING_RADIUS, RING_RADIUS, 0, Math.PI * 2, false, 0)
        .getPoints(128)
        .map(point => new THREE.Vector3(point.x, 0, point.y));
      const ringGeometry = new THREE.BufferGeometry().setFromPoints(ringPoints);
      const ringMaterial = new THREE.LineBasicMaterial({ color: '#2c3848' });
      trash.push(ringGeometry, ringMaterial);
      const orbitRing = new THREE.LineLoop(ringGeometry, ringMaterial);
      rig.add(orbitRing);

      const starCount = 180;
      const starPositions = new Float32Array(starCount * 3);
      for (let index = 0; index < starCount; index += 1) {
        const radius = 30 + (index % 19) * 1.6;
        const theta = index * 2.399963;
        starPositions[index * 3] = Math.cos(theta) * radius;
        starPositions[index * 3 + 1] = ((index % 13) - 6) * 1.35;
        starPositions[index * 3 + 2] = Math.sin(theta) * radius;
      }
      const starGeometry = new THREE.BufferGeometry();
      starGeometry.setAttribute('position', new THREE.BufferAttribute(starPositions, 3));
      const starMaterial = new THREE.PointsMaterial({ color: '#8b97a8', size: 0.18, sizeAttenuation: true });
      trash.push(starGeometry, starMaterial);
      scene.add(new THREE.Points(starGeometry, starMaterial));

      const clouds = new Map<string, { mesh: THREE.Mesh; material: THREE.MeshStandardMaterial; color: string }>();
      const cloudGeometry = new THREE.SphereGeometry(2.3, 32, 24);
      const dotGeometry = new THREE.SphereGeometry(0.16, 12, 10);
      const hostMaterial = new THREE.MeshBasicMaterial({ color: '#f4f7fb' });
      trash.push(cloudGeometry, dotGeometry, hostMaterial, {
        dispose: () => clouds.forEach(cloud => cloud.material.dispose()),
      });

      const hosts = new Map<string, THREE.Mesh>();
      const groupedHosts = new Set<string>();
      const angles = new Map<string, number>();
      const networks = new Map<string, string>();
      const meshes: THREE.Mesh[] = [];
      let membershipRevision = 0;
      const locateHost = (id: string) => {
        let dot = hosts.get(id);
        if (dot && (groupedHosts.has(id) || dot.userData.membershipRevision === membershipRevision)) return dot;
        const asn = geoAsn(getGeo(id));
        const groupId = asn ? networks.get(asn) : isExternalIPv4(id) ? UNKNOWN_WAN_GROUP : undefined;
        const parent = (groupId && clouds.get(groupId)?.mesh) || rig;
        dot ??= new THREE.Mesh(dotGeometry, hostMaterial);
        dot.userData.membershipRevision = membershipRevision;
        if (dot.parent === parent) return dot;
        let hash = 0;
        for (const char of id) hash = (Math.imul(hash, 31) + char.charCodeAt(0)) >>> 0;
        const angle = hash * 2.399963;
        dot.position.set(Math.cos(angle), ((hash % 23) - 11) / 12, Math.sin(angle)).multiplyScalar(1.95);
        parent.add(dot);
        hosts.set(id, dot);
        return dot;
      };

      const syncGroups = (groups: readonly GalaxyViewGroup[]) => {
        membershipRevision += 1;
        syncGalaxyAngles(angles, groups.map(group => group.id));
        for (const [id, cloud] of clouds) {
          if (angles.has(id)) continue;
          cloud.mesh.removeFromParent();
          cloud.material.dispose();
          clouds.delete(id);
        }

        groupedHosts.clear();
        networks.clear();
        meshes.length = 0;
        groups.forEach(group => {
          for (const asn of group.networks) networks.set(asn, group.id);
          const color = sphereColor(group);
          let cloud = clouds.get(group.id);
          if (!cloud) {
            const material = new THREE.MeshStandardMaterial({
              color,
              emissive: color,
              transparent: true,
              roughness: 0.4,
              metalness: 0.08,
              depthWrite: false,
            });
            const mesh = new THREE.Mesh(cloudGeometry, material);
            mesh.userData.groupId = group.id;
            rig.add(mesh);
            cloud = { mesh, material, color };
            clouds.set(group.id, cloud);
          } else if (cloud.color !== color) {
            cloud.color = color;
            cloud.material.color.set(color);
            cloud.material.emissive.copy(cloud.material.color);
          }
          const { mesh } = cloud;
          meshes.push(mesh);
          group.addresses.forEach((id, addressIndex) => {
            if (groupedHosts.has(id)) return;
            const dot = hosts.get(id) ?? new THREE.Mesh(dotGeometry, hostMaterial);
            groupedHosts.add(id);
            hosts.set(id, dot);
            if (dot.parent !== mesh) mesh.add(dot);
            dot.position.copy(addressOffset(addressIndex, group.addresses.length));
          });
        });
      };

      let shots: Projectile[] = [];
      unsubscribeShots = subscribeProjectiles(shot => {
        shots = computeProjectiles(shots, [shot], 24, 800);
      });

      // Cross-galaxy shots use the original Overview core shape and glow, baked
      // into a camera-facing billboard. Textures cache by shape and color.
      const spriteTextures = new Map<string, THREE.CanvasTexture>();
      const spriteFor = (shot: Projectile): THREE.CanvasTexture => {
        const key = `${shot.shape}:${shot.color}`;
        const cached = spriteTextures.get(key);
        if (cached) return cached;
        const texCanvas = document.createElement('canvas');
        texCanvas.width = 64;
        texCanvas.height = 64;
        const texCtx = texCanvas.getContext('2d');
        if (texCtx) drawProjectile(texCtx, { ...shot, origBytes: 1500, respBytes: 500 }, 32, 32, 1);
        const texture = new THREE.CanvasTexture(texCanvas);
        trash.push(texture);
        spriteTextures.set(key, texture);
        return texture;
      };
      const pulses: THREE.Sprite[] = [];
      const start = new THREE.Vector3();
      const end = new THREE.Vector3();
      const midpoint = new THREE.Vector3();

      const raycaster = new THREE.Raycaster();
      const pointer = new THREE.Vector2();
      const scratch = new THREE.Vector3();

      const pick = (event: { clientX: number; clientY: number }): string | null => {
        const bounds = canvas.getBoundingClientRect();
        if (bounds.width === 0 || bounds.height === 0) return null;
        pointer.x = ((event.clientX - bounds.left) / bounds.width) * 2 - 1;
        pointer.y = -((event.clientY - bounds.top) / bounds.height) * 2 + 1;
        camera.updateMatrixWorld();
        raycaster.setFromCamera(pointer, camera);
        const hit = raycaster.intersectObjects(meshes, false)[0];
        const groupId = hit?.object.userData.groupId;
        return typeof groupId === 'string' ? groupId : null;
      };

      let hovered: string | null = null;
      onPointerMove = event => {
        const id = pick(event);
        if (id === null) {
          hovered = null;
          return;
        }
        if (id === hovered) return;
        hovered = id;
        onSelectRef.current(id);
      };
      onClick = event => {
        event.stopPropagation();
        onSelectRef.current(pick(event));
      };
      canvas.addEventListener('pointermove', onPointerMove);
      canvas.addEventListener('click', onClick);
      const zoom = (factor: number) => {
        const next = Math.min(90, Math.max(5, cameraOffset.length() * factor));
        if (next >= 18) focusedId = null;
        else if (factor < 1 && !focusedId) focusedId = selectedIdRef.current;
        cameraOffset.setLength(next);
        onCameraDistanceRef.current?.(next);
      };
      onWheel = event => {
        event.preventDefault();
        zoom(event.deltaY > 0 ? 1.08 : 0.92);
      };
      let previousSpan = 0;
      const pinch = (event: TouchEvent) => {
        if (event.touches.length !== 2) {
          previousSpan = 0;
          return;
        }
        const [first, second] = [event.touches[0], event.touches[1]];
        const span = Math.hypot(first.clientX - second.clientX, first.clientY - second.clientY);
        if (event.type === 'touchmove' && previousSpan && span) zoom(previousSpan / span);
        previousSpan = span;
      };
      for (const type of ['touchstart', 'touchmove', 'touchend', 'touchcancel'] as const) {
        wrap.addEventListener(type, pinch, { passive: true, signal: touchListeners.signal });
      }
      canvas.addEventListener('wheel', onWheel, { passive: false });
      onCameraDistanceRef.current?.(cameraOffset.length());

      const resize = () => {
        const width = Math.max(wrap.clientWidth, 1);
        const height = Math.max(wrap.clientHeight, 1);
        renderer?.setSize(width, height, false);
        const ratio = Math.min(window.devicePixelRatio || 1, 2);
        trafficCanvas.width = Math.round(width * ratio);
        trafficCanvas.height = Math.round(height * ratio);
        traffic.setTransform(ratio, 0, 0, ratio, 0, 0);
        camera.aspect = width / height;
        camera.updateProjectionMatrix();
      };
      resize();
      if (typeof ResizeObserver === 'function') {
        observer = new ResizeObserver(resize);
        observer.observe(wrap);
      }

      const layoutLabels = () => {
        const width = wrap.clientWidth;
        const height = wrap.clientHeight;
        if (width === 0 || height === 0) return;
        const nodes = Array.from(labelRoot.querySelectorAll('.vibes-galaxy-label'));
        const byAnchor = new Map<string, HTMLElement[]>();
        for (const node of nodes) {
          if (!(node instanceof HTMLElement)) continue;
          const anchor = node.dataset.anchor;
          if (!anchor) continue;
          const list = byAnchor.get(anchor) ?? [];
          list.push(node);
          byAnchor.set(anchor, list);
        }

        type Placed = ScreenLabel & { node: HTMLElement };
        const placed: Placed[] = [];
        const hidden: HTMLElement[] = [];

        for (const [id, cloud] of clouds) {
          const labels = byAnchor.get(id) ?? [];
          labels.sort((a, b) => Number(a.dataset.index) - Number(b.dataset.index));
          cloud.mesh.getWorldPosition(scratch);
          scratch.project(camera);
          const behind = scratch.z < -1 || scratch.z > 1;
          const anchorX = (scratch.x * 0.5 + 0.5) * width;
          const anchorY = (-scratch.y * 0.5 + 0.5) * height;
          let cursor = anchorY + 14;
          for (const node of labels) {
            if (behind || !Number.isFinite(anchorX) || !Number.isFinite(anchorY)) {
              hidden.push(node);
              continue;
            }
            const kind = node.dataset.kind ?? '';
            if (id === focusedId && kind !== 'group') {
              hidden.push(node);
              continue;
            }
            const text = node.textContent ?? '';
            const boxWidth = labelWidth(text, kind);
            const x = anchorX - boxWidth / 2;
            placed.push({ node, kind, x, y: cursor, width: boxWidth, height: LABEL_HEIGHT });
            cursor += LABEL_HEIGHT + 4;
          }
        }

        const kept = new Set(dropOverlapping(placed));
        for (const item of placed) {
          const shown = kept.has(item);
          item.node.style.left = `${item.x}px`;
          item.node.style.top = `${item.y}px`;
          item.node.style.visibility = shown ? 'visible' : 'hidden';
          item.node.style.pointerEvents = shown ? 'auto' : 'none';
        }
        for (const node of hidden) {
          node.style.visibility = 'hidden';
          node.style.pointerEvents = 'none';
        }
      };

      const focusCenter = new THREE.Vector3();
      let previousGroups: GalaxyViewGroup[] | undefined;
      const project = (point: THREE.Vector3) => {
        point.project(camera);
        return {
          x: (point.x + 1) * wrap.clientWidth / 2,
          y: (1 - point.y) * wrap.clientHeight / 2,
        };
      };

      let previousConnections: Connection[] | undefined;
      let previousFocus: THREE.Mesh | undefined;
      let previousMembership = -1;
      let focusedConnections: Connection[] = [];
      const drawFocusedConnections = (focus: THREE.Mesh, points: ReadonlyMap<string, Point>) => {
        const { connections } = useNetworkStore.getState();
        if (previousConnections !== connections || previousFocus !== focus || previousMembership !== membershipRevision) {
          previousConnections = connections;
          previousFocus = focus;
          previousMembership = membershipRevision;
          focusedConnections = connections.filter(edge =>
            edge.source !== edge.target && points.has(edge.source) && points.has(edge.target)
          );
        }
        const { connectionLifetime, edgeWidthIntensity } = usePhysicsStore.getState();
        const theme = useThemeStore.getState().theme;
        const now = Date.now();
        const active = focusedConnections.filter(edge => now - edge.lastActive < connectionLifetime);
        const degree = new Map<string, number>();
        const bytesFor = (edge: Connection) => edge.byteCount || edge.size || (edge.weight ?? 1) * 512;
        let maxBytes = 1;
        for (const edge of active) {
          degree.set(edge.source, (degree.get(edge.source) ?? 0) + 1);
          degree.set(edge.target, (degree.get(edge.target) ?? 0) + 1);
          maxBytes = Math.max(maxBytes, bytesFor(edge));
        }
        for (const edge of active) {
          const source = points.get(edge.source);
          const target = points.get(edge.target);
          if (!source || !target) continue;
          const control = edgeControlPoint(edge.source, source, edge.target, target);
          drawConnectionStroke(traffic, source, target, control, {
            protocol: edge.protocol,
            alpha: Math.max(0, 1 - (now - edge.lastActive) / connectionLifetime),
            weight: edge.weight ?? 1,
            thickness: calculateRelativeEdgeWidth(bytesFor(edge), maxBytes, edgeWidthIntensity),
          }, Math.max(degree.get(edge.source) ?? 1, degree.get(edge.target) ?? 1), theme);
        }
      };

      const clock = new THREE.Clock();
      const tick = () => {
        frame = requestAnimationFrame(tick);
        const delta = Math.min(clock.getDelta(), 0.05);
        if (!focusedId) orbitPhase = (orbitPhase + delta * ORBIT_RADIANS_PER_SECOND) % (2 * Math.PI);
        if (previousGroups !== groupsRef.current) {
          previousGroups = groupsRef.current;
          syncGroups(previousGroups);
          if (focusedId && !clouds.has(focusedId)) focusedId = null;
        }
        const now = performance.now();
        shots = shots.filter(shot => now - shot.startTime < shot.duration * 1000);
        const activeHosts = new Set<string>();
        for (const shot of shots) {
          activeHosts.add(shot.sourceId);
          activeHosts.add(shot.targetId);
        }
        for (const [id, dot] of hosts) {
          if (groupedHosts.has(id) || activeHosts.has(id)) continue;
          dot.removeFromParent();
          hosts.delete(id);
        }
        const active = selectedIdRef.current;
        for (const [id, cloud] of clouds) {
          const angle = (angles.get(id) ?? 0) + orbitPhase;
          cloud.mesh.position.set(Math.cos(angle) * RING_RADIUS, 0, Math.sin(angle) * RING_RADIUS);
          const on = id === active;
          cloud.material.opacity = id === focusedId ? 0.16 : on ? 0.8 : 0.42;
          cloud.material.emissiveIntensity = on ? 0.55 : 0;
          cloud.mesh.scale.setScalar(on ? 1.08 : 1);
        }
        scene.updateMatrixWorld(true);
        const focus = focusedId ? clouds.get(focusedId)?.mesh : undefined;
        orbitRing.visible = !focus;
        focusCenter.set(0, 0, 0);
        focus?.getWorldPosition(focusCenter);
        cameraTarget.lerp(focusCenter, 1 - Math.exp(-delta * 12));
        camera.position.copy(cameraTarget).add(cameraOffset);
        camera.lookAt(cameraTarget);
        camera.updateMatrixWorld(true);
        traffic.clearRect(0, 0, wrap.clientWidth, wrap.clientHeight);
        const { linesEnabled, pulsesEnabled } = useSettingsStore.getState();
        if (focus) {
          const points = new Map<string, Point>();
          for (const [id, dot] of hosts) {
            if (dot.parent === focus && groupedHosts.has(id)) points.set(id, project(dot.getWorldPosition(scratch)));
          }
          if (linesEnabled) drawFocusedConnections(focus, points);
          traffic.font = '12px ui-monospace, monospace';
          traffic.fillStyle = '#e7eef7';
          for (const [id, point] of points) traffic.fillText(id, point.x + 8, point.y - 6);
        }
        const count = pulsesEnabled ? shots.length : 0;
        for (let i = 0; i < Math.max(count, pulses.length); i++) {
          if (i >= count) {
            if (pulses[i]) pulses[i].visible = false;
            continue;
          }
          const shot = shots[i];
          const source = locateHost(shot.sourceId);
          const target = locateHost(shot.targetId);
          source.getWorldPosition(start);
          target.getWorldPosition(end);
          const progress = (now - shot.startTime) / (shot.duration * 1000);
          if (focus && source.parent === focus && target.parent === focus) {
            if (pulses[i]) pulses[i].visible = false;
            if (progress >= 0) {
              const from = project(start);
              const to = project(end);
              const control = edgeControlPoint(shot.sourceId, from, shot.targetId, to);
              const point = pointOnEdge(from, to, control, progress);
              drawProjectile(traffic, shot, point.x, point.y, 1);
            }
            continue;
          }
          if (!pulses[i]) {
            const material = new THREE.SpriteMaterial({ transparent: true, depthWrite: false, blending: THREE.AdditiveBlending });
            trash.push(material);
            pulses[i] = new THREE.Sprite(material);
            scene.add(pulses[i]);
          }
          const pulse = pulses[i];
          pulse.visible = progress >= 0 && progress <= 1;
          const material = pulse.material as THREE.SpriteMaterial;
          const texture = spriteFor(shot);
          if (material.map !== texture) {
            material.map = texture;
            material.needsUpdate = true;
          }
          midpoint.lerpVectors(start, end, Math.max(0, Math.min(1, progress)));
          pulse.position.copy(midpoint);
          pulse.scale.setScalar(0.8 + Math.log1p(shot.origBytes + shot.respBytes) * 0.12);
        }
        layoutLabels();
        renderer?.render(scene, camera);
      };
      tick();
    } catch {
      cleanup();
      setUnavailable(true);
      return undefined;
    }

    return cleanup;
  }, [unavailable]);

  return (
    <section
      ref={wrapRef}
      aria-label="Galaxy"
      onClick={() => onSelect(null)}
      style={{
        position: 'relative',
        width: '100%',
        height: '100%',
        minHeight: 420,
        touchAction: 'none',
        overflow: 'hidden',
        background: '#0c1118',
        color: '#e7eef7',
        fontFamily: 'ui-sans-serif, system-ui, sans-serif',
      }}
    >
      <style>{'.vibes-galaxy-label{position:absolute;left:0;top:0;visibility:hidden;pointer-events:auto;white-space:nowrap}'}</style>
      {unavailable ? (
        <p style={{ position: 'relative', zIndex: 2, margin: 16 }}>3D view unavailable</p>
      ) : (
        <canvas ref={canvasRef} aria-hidden style={{ display: 'block', width: '100%', height: '100%' }} />
      )}
      <canvas ref={trafficRef} aria-hidden style={{ position: 'absolute', inset: 0, width: '100%', height: '100%', pointerEvents: 'none' }} />
      <div ref={labelsRef} style={{ position: 'absolute', inset: 0, zIndex: 1, pointerEvents: 'none' }}>
        {groups.map(group => {
          const items = labelItems(group, detail);
          const color = sphereColor(group);
          return items.map((item, index) => {
            const selectedGroup = group.id === selectedId;
            const style: CSSProperties = unavailable
              ? {
                  position: 'relative',
                  display: 'block',
                  margin: '0 16px 2px',
                  visibility: 'visible',
                  pointerEvents: 'auto',
                  whiteSpace: 'nowrap',
                }
              : {
                  pointerEvents: 'auto',
                  whiteSpace: 'nowrap',
                };
            return (
              <div
                key={`${group.id}:${item.kind}:${index}`}
                className={unavailable ? undefined : 'vibes-galaxy-label'}
                data-anchor={group.id}
                data-kind={item.kind}
                data-index={index}
                onMouseEnter={() => onSelect(group.id)}
                onClick={event => {
                  event.stopPropagation();
                  onSelect(group.id);
                }}
                style={{
                  ...style,
                  font: item.kind === 'group'
                    ? '600 14px/20px ui-sans-serif, system-ui, sans-serif'
                    : '12px/20px ui-monospace, SFMono-Regular, Menlo, monospace',
                  color: item.kind === 'group' ? '#f4f7fb' : '#c5d0de',
                  textShadow: '0 1px 2px rgba(0,0,0,0.85)',
                  cursor: 'pointer',
                  boxShadow: selectedGroup && item.kind === 'group' ? 'inset 0 -1px 0 #d5dde8' : 'none',
                }}
              >
                {item.kind === 'group' ? (
                  <span
                    aria-hidden
                    style={{
                      display: 'inline-block',
                      width: 8,
                      height: 8,
                      marginRight: 6,
                      borderRadius: 8,
                      backgroundColor: color,
                      verticalAlign: 'middle',
                    }}
                  />
                ) : null}
                {item.text}
              </div>
            );
          });
        })}
      </div>
      {selected ? <DetailPanel group={selected} /> : null}
    </section>
  );
}
