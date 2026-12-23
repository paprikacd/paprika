import type { ResourceMeter } from "@/gen/paprika/v1/api_pb"
import { ResourceUnit } from "@/gen/paprika/v1/api_pb"
import { cn } from "@/lib/utils"

import { HOT_REQUEST_RATIO, inUnit, unitName } from "./capacity-meter"
import { numbersAreReal } from "./data-state"

/**
 * What is left of one resource: the figure first, then a bar with what is in
 * use and a mark where the reservations end.
 *
 * `ResourceMeter` carries a state per part, because reserved and allocatable
 * come from the Kubernetes API while use needs a metrics provider. A part that
 * is not reported is named as missing, never drawn as zero. The caller says
 * why, once for all its meters.
 */
export function RoomMeter({
  label,
  meter,
}: {
  label: string
  meter: ResourceMeter
}) {
  const usedReal = numbersAreReal(meter.usedState)
  const reservedReal = numbersAreReal(meter.requestedState)
  if (!numbersAreReal(meter.allocatableState) || meter.allocatable <= 0) {
    return (
      <div className="pt-1.5">
        <p>{label}</p>
        <p className="text-note text-muted-foreground">Not reported</p>
      </div>
    )
  }

  const { unit, allocatable } = meter
  const share = (value: number) => Math.min(100, (value / allocatable) * 100)
  const amount = (value: number) => {
    const converted = inUnit(value, unit)
    return unit === ResourceUnit.BYTES || converted >= 100
      ? Math.round(converted).toLocaleString()
      : converted.toFixed(1)
  }
  const hot = reservedReal && meter.requested / allocatable > HOT_REQUEST_RATIO
  const parts = [
    usedReal ? `${amount(meter.used)} in use` : "use not reported",
    reservedReal ? `${amount(meter.requested)} reserved` : "reservations not reported",
  ]

  return (
    <div className="grid gap-1.5 pt-2">
      <p className="flex items-baseline justify-between gap-2">
        <span>{label}</span>
        {reservedReal ? (
          <span
            className={cn(
              "font-semibold tabular-nums",
              hot && "text-status-degraded-text"
            )}
          >
            {amount(Math.max(0, allocatable - meter.requested))} {unitName(unit)} free
            {hot ? ", nearly full" : ""}
          </span>
        ) : null}
      </p>
      <div
        role="meter"
        aria-label={`${label} in use`}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={usedReal ? Math.round(share(meter.used)) : undefined}
        aria-valuetext={`${parts.join(", ")}, of ${amount(allocatable)} ${unitName(unit)}`}
        className="relative h-2.5 bg-inset"
      >
        {usedReal ? (
          <span
            style={{ width: `${share(meter.used)}%` }}
            className="absolute inset-y-0 left-0 bg-chart-2"
          />
        ) : null}
        {reservedReal ? (
          <span
            style={{ left: `${share(meter.requested)}%` }}
            className={cn(
              "absolute -inset-y-1 w-0.5",
              hot ? "bg-status-degraded-text" : "bg-line"
            )}
          />
        ) : null}
      </div>
      <p className="text-note text-muted-foreground tabular-nums">
        {parts.join(", ")}, of {amount(allocatable)}
      </p>
    </div>
  )
}
