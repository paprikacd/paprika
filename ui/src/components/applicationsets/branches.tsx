import { cn } from "@/lib/utils"

/**
 * Where one piece of line splits into several of the same height, `row` apart,
 * around its own middle. What has not happened yet is drawn pale.
 */
export function Branches({
  count,
  row,
  ahead = false,
  className,
}: {
  count: number
  row: number
  ahead?: boolean
  className?: string
}) {
  const height = count * row
  const middle = height / 2
  return (
    <svg
      aria-hidden="true"
      viewBox={`0 0 100 ${height}`}
      preserveAspectRatio="none"
      style={{ height }}
      fill="none"
      strokeWidth={5}
      className={cn(
        "w-full overflow-visible",
        ahead ? "stroke-ahead" : "stroke-line",
        className
      )}
    >
      {Array.from({ length: count }, (_value, index) => {
        const y = index * row + row / 2
        return (
          <path
            key={index}
            vectorEffect="non-scaling-stroke"
            d={`M0 ${middle}C50 ${middle} 50 ${y} 100 ${y}`}
          />
        )
      })}
    </svg>
  )
}
