/**
 * Human description of the capture source the SERVER reports (the `mode` the
 * WebSocket announces), for the Settings panel. Viewers cannot change the source
 * on a public host, so this is information, not a control.
 */
export interface CaptureSourceDescription {
  readonly label: string;
  readonly detail: string;
}

const DESCRIPTIONS: Record<string, CaptureSourceDescription> = {
  s3_zeek_conn: {
    label: 'Zeek sensor logs (S3)',
    detail: "The sensor's Zeek conn logs, replayed about one 5-minute window behind live.",
  },
  real: { label: 'Live capture', detail: "Packets captured live on the server's configured interface." },
  dumpcap: { label: 'Live capture (dumpcap)', detail: 'Packets from the dumpcap ring buffer on the server.' },
  pcap_replay: { label: 'Capture file replay', detail: 'A packet capture file configured on the server.' },
  streamed_syslog: { label: 'Streamed firewall syslog', detail: 'FortiOS syslog streamed from the event NOC.' },
  syslog_replay: { label: 'Archive replay', detail: 'Recorded syslog history, not live traffic.' },
  zeek_conn: { label: 'Zeek over TCP', detail: 'Zeek conn records sent to the server over TCP.' },
  netflow_v9: { label: 'NetFlow v9', detail: 'Flow records exported to the server.' },
  simulated: { label: 'Simulated traffic', detail: 'Synthetic traffic: no real source is configured.' },
};

export function describeCaptureSource(serverMode: string | null | undefined): CaptureSourceDescription {
  if (!serverMode || serverMode === 'unknown') {
    return { label: 'Connecting', detail: 'Waiting for the server to report its source.' };
  }
  return DESCRIPTIONS[serverMode] ?? { label: serverMode, detail: 'Configured on the server.' };
}
