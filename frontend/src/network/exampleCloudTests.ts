// Example records for tests. This is not a live ThousandEyes stream.
import type { GalaxyViewGroup } from '../components/GalaxyView';

export const EXAMPLE_CLOUD_TESTS: GalaxyViewGroup[] = [
  {
    id: 'aws',
    label: 'AWS',
    networks: ['AS16509'],
    addresses: ['52.95.110.1'],
    measurement: 42,
    measurementName: 'delay',
    color: 'hsl(30, 90%, 55%)',
    bgpPaths: [{ path: '16509 3356 15169', prefix: '52.95.110.0/24', monitor: 'sjc1' }],
  },
  {
    id: 'azure',
    label: 'Azure',
    networks: ['AS8075'],
    addresses: ['20.112.52.10'],
    measurement: 36,
    measurementName: 'delay',
    color: 'hsl(206, 85%, 54%)',
    bgpPaths: [],
  },
  {
    id: 'gcp',
    label: 'Google Cloud',
    networks: ['AS15169'],
    addresses: ['142.250.72.14'],
    measurement: 29,
    measurementName: 'delay',
    color: 'hsl(136, 55%, 48%)',
    bgpPaths: [],
  },
  {
    id: 'unmeasured',
    label: 'Unmeasured',
    networks: ['AS13335'],
    addresses: ['1.1.1.1'],
    measurement: null,
    measurementName: 'delay',
    color: null,
    bgpPaths: [],
  },
];
