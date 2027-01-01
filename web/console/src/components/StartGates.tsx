import { Panel } from "../ui/Panel";
import { Stat, StatGrid } from "../ui/Stat";

export interface StartGatesSnapshot {
  environment?: string;
  laboratory?: boolean;
  production_ready?: boolean;
  protocol_status?: string;
  gated_flags_on?: string[];
  speech_assist?: boolean;
}

function yesNo(value: boolean | undefined, yes: string, no: string): string | null {
  if (value === undefined) return null;
  return value ? yes : no;
}

export function StartGatesPanel({ gates }: { gates: StartGatesSnapshot | undefined }) {
  const flags = gates?.gated_flags_on;
  const flagsOn = flags === undefined ? null : flags.length === 0 ? "None" : flags.join(", ");
  return (
    <Panel
      title="Start gates"
      description="Observed from this process. These readings do not approve protocol content, turn a gated flag on, or make the system production-ready."
    >
      <StatGrid label="Production start gates">
        <Stat label="Environment" value={gates?.environment || null} />
        <Stat
          label="Laboratory"
          value={yesNo(gates?.laboratory, "Yes", "No")}
          tone={gates?.laboratory === false ? "red" : "neutral"}
        />
        <Stat label="Protocol" value={gates?.protocol_status || null} />
        <Stat
          label="Production ready"
          value={yesNo(gates?.production_ready, "Yes", "No")}
          tone={gates?.production_ready ? "green" : "neutral"}
        />
        <Stat
          label="Gated flags on"
          value={flagsOn}
          tone={flags && flags.length > 0 ? "red" : "neutral"}
        />
        <Stat
          label="Speech assist"
          value={yesNo(gates?.speech_assist, "On", "Off")}
          tone={gates?.speech_assist ? "red" : "neutral"}
        />
      </StatGrid>
    </Panel>
  );
}
