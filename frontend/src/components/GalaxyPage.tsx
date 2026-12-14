/** @jsxRuntime classic */
/** @jsx jsx */
import React, { useEffect, useMemo, useState, type ReactNode } from 'react';
import { throttle } from 'lodash';
import { combineGalaxies, isWanHost } from '../network/trafficGalaxies';
import { useNetworkStore } from '../stores/networkStore';
import { getGeo, requestGeo, subscribeGeo } from '../utils/geoLookup';
import { spawnProjectile } from './projectiles';
import { GalaxyView, type GalaxyViewGroup } from './GalaxyView';
import { detailLevel, type CloudTestRecord, type GalaxyGroup, type Measurement } from '../network/galaxyRules';
import {
  clearCloudTests,
  galaxySnapshot,
  publishCloudTests,
  setGalaxyDistance,
  setGalaxyMeasurement,
  subscribeGalaxyMembership,
} from '../network/galaxyMembership';

function jsx(type: React.ElementType, props: Record<string, unknown> | null, ...children: ReactNode[]): JSX.Element {
  if (!props) return React.createElement(type, null, ...children);
  const next: Record<string, unknown> = {};
  for (const key of Object.keys(props)) {
    if (key === '__self' || key === '__source') continue;
    next[key] = props[key];
  }
  return React.createElement(type, next, ...children);
}

// Example records for the preview button. This is not a live ThousandEyes stream.
const AWS_HOST = '52.95.110.1';
const AWS_PEER = '52.95.110.2';
const AZURE_HOST = '20.112.52.10';

const EXAMPLE_RECORDS: CloudTestRecord[] = [
  {
    testId: 'example-aws',
    targetAddress: AWS_HOST,
    targetNetwork: '16509',
    targetLabel: 'AWS',
    path: ['64512', '16509'],
    delayMs: 42,
    jitterMs: 8,
    lossPercent: 0,
    bgpPath: '16509 3356 15169',
    bgpPrefix: '52.95.110.0/24',
    bgpMonitor: 'sjc1',
  },
  {
    testId: 'example-aws-peer',
    targetAddress: AWS_PEER,
    targetNetwork: '16509',
    targetLabel: 'AWS',
    path: ['16509'],
    delayMs: null,
    jitterMs: null,
    lossPercent: null,
    bgpPath: null,
    bgpPrefix: null,
    bgpMonitor: null,
  },
  {
    testId: 'example-azure',
    targetAddress: AZURE_HOST,
    targetNetwork: '8075',
    targetLabel: 'Azure',
    path: ['8075'],
    delayMs: 36,
    jitterMs: 4,
    lossPercent: 0,
    bgpPath: null,
    bgpPrefix: null,
    bgpMonitor: null,
  },
  {
    testId: 'example-google',
    targetAddress: '142.250.72.14',
    targetNetwork: '15169',
    targetLabel: 'Google Cloud',
    path: ['15169'],
    delayMs: 29,
    jitterMs: 3,
    lossPercent: 0,
    bgpPath: null,
    bgpPrefix: null,
    bgpMonitor: null,
  },
  {
    testId: 'example-unmeasured',
    targetAddress: '1.1.1.1',
    targetNetwork: '13335',
    targetLabel: 'Unmeasured',
    path: ['13335'],
    delayMs: null,
    jitterMs: null,
    lossPercent: null,
    bgpPath: null,
    bgpPrefix: null,
    bgpMonitor: null,
  },
];

function playExampleConnection(targetId: string) {
  const startTime = performance.now();
  spawnProjectile({
    id: `preview-${startTime}`, edgeKey: [AWS_HOST, targetId].sort().join('<->'),
    sourceId: AWS_HOST, targetId,
    color: '#55eeff', shape: 'diamond', radius: 4, duration: 2,
    startTime, origBytes: 1200, respBytes: 400,
  });
}

function toViewGroups(groups: readonly GalaxyGroup[], measurement: Measurement): GalaxyViewGroup[] {
  return groups.map(group => ({
    id: group.id,
    label: group.label,
    networks: group.networks,
    addresses: group.addresses,
    measurement: group.measurement,
    measurementName: measurement,
    color: group.color,
    bgpPaths: group.bgpPaths,
  }));
}

export const GalaxyPage: React.FC = () => {
  const [observed, setObserved] = useState(() => ({ nodes: useNetworkStore.getState().nodes }));
  const [snapshot, setSnapshot] = useState(galaxySnapshot);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [cameraDistance, setCameraDistance] = useState(46);
  const [showObservedWan, setShowObservedWan] = useState(false);

  useEffect(() => {
    if (new URLSearchParams(window.location.search).get('preview') === '1') {
      const snap = galaxySnapshot();
      publishCloudTests(EXAMPLE_RECORDS, snap.distance, snap.measurement);
    }
    setSnapshot(galaxySnapshot());
    return subscribeGalaxyMembership(() => setSnapshot(galaxySnapshot()));
  }, []);

  const preview = snapshot.records === EXAMPLE_RECORDS;
  useEffect(() => {
    if (preview || new URLSearchParams(window.location.search).get('preview') === '1') return;
    const controller = new AbortController();
    let next: ReturnType<typeof setTimeout> | undefined;
    const refresh = async () => {
      try {
        const response = await fetch('/api/cloud-tests', { signal: controller.signal, cache: 'no-store' });
        if (response.status === 404) return;
        if (response.ok && response.headers.get('Content-Type')?.includes('application/json')) {
          const records: CloudTestRecord[] = await response.json();
          const current = galaxySnapshot();
          if (!controller.signal.aborted && current.records !== EXAMPLE_RECORDS &&
              Array.isArray(records) && JSON.stringify(records) !== JSON.stringify(current.records)) {
            publishCloudTests(records, current.distance, current.measurement);
          }
        }
      } catch {
        // Keep the last snapshot while the local endpoint is unavailable.
      }
      if (!controller.signal.aborted) next = setTimeout(refresh, 5000);
    };
    void refresh();
    return () => {
      controller.abort();
      clearTimeout(next);
    };
  }, [preview]);

  useEffect(() => {
    if (preview) return;
    // The trailing call keeps the latest state flowing during continuous capture.
    const refresh = throttle(() => {
      const { nodes } = useNetworkStore.getState();
      setObserved({ nodes });
    }, 250);
    const unsubscribeGeo = subscribeGeo(refresh);
    const unsubscribeNetwork = useNetworkStore.subscribe((state, previous) => {
      if (state.nodes !== previous.nodes) refresh();
    });
    refresh();
    return () => {
      unsubscribeGeo();
      unsubscribeNetwork();
      refresh.cancel();
    };
  }, [preview]);

  useEffect(() => {
    if (preview) return;
    for (const node of observed.nodes) {
      if (isWanHost(node)) requestGeo(node.id);
    }
  }, [observed, preview]);

  const groups = useMemo(() => {
    const source = preview
      ? snapshot.groups.filter(group => group.measurement !== null)
      : combineGalaxies(snapshot.groups, observed.nodes, getGeo, { showObservedWan });
    return toViewGroups(source, snapshot.measurement);
  }, [snapshot.groups, snapshot.measurement, observed, preview, showObservedWan]);
  const detail = detailLevel(cameraDistance);

  return (
    <div style={{ position: 'relative', width: '100%', height: '100%' }}>
      <GalaxyView
        groups={groups}
        detail={detail}
        selectedId={selectedId}
        onSelect={setSelectedId}
        onCameraDistance={setCameraDistance}
      />
      <div
        style={{
          position: 'absolute',
          top: 12,
          left: 12,
          zIndex: 2,
          display: 'flex',
          gap: 8,
          alignItems: 'center',
          flexWrap: 'wrap',
          right: 12,
          padding: 8,
          background: 'rgba(12, 17, 24, 0.88)',
          color: '#e8eef6',
          borderRadius: 8,
          font: '13px/1.3 sans-serif',
        }}
      >
        {preview && (
          <React.Fragment>
            <button type="button" onClick={() => playExampleConnection(AZURE_HOST)}>Demo laser: AWS → Azure</button>
            <button type="button" onClick={() => playExampleConnection(AWS_PEER)}>Demo traffic inside AWS</button>
          </React.Fragment>
        )}
        <label>
          Distance{' '}
          <input
            type="number"
            min={0}
            max={8}
            value={snapshot.distance}
            onChange={event => {
              const next = Number(event.target.value);
              if (Number.isFinite(next)) setGalaxyDistance(Math.max(0, Math.min(8, Math.floor(next))));
            }}
            style={{ width: 56 }}
          />
        </label>
        <label>
          Measurement{' '}
          <select
            value={snapshot.measurement}
            onChange={event => setGalaxyMeasurement(event.target.value as Measurement)}
          >
            <option value="delay">Delay</option>
            <option value="jitter">Jitter</option>
            <option value="loss">Loss</option>
          </select>
        </label>
        {!preview && (
          <label title="Also show observed WAN targets that no ThousandEyes test covers">
            <input
              type="checkbox"
              checked={showObservedWan}
              onChange={event => setShowObservedWan(event.target.checked)}
            />{' '}
            Show observed WAN
          </label>
        )}
        <button type="button" onClick={() => publishCloudTests(EXAMPLE_RECORDS, snapshot.distance, snapshot.measurement)}>
          Load example records
        </button>
        <button type="button" onClick={() => clearCloudTests()}>
          Clear
        </button>
        <span>
          {snapshot.records.some(record => record.testId.startsWith('example-'))
            ? 'Example records. This is not a live ThousandEyes stream.'
            : snapshot.records.length > 0
              ? 'Measurements loaded.'
              : showObservedWan
                ? groups.length ? 'Showing observed WAN targets.' : 'No WAN hosts yet.'
                : 'No ThousandEyes targets yet. Enable "Show observed WAN" for observed targets.'}
        </span>
      </div>
    </div>
  );
};
