import type { SVGProps } from "react"

export interface ProviderBrandLogoProps extends SVGProps<SVGSVGElement> {
  type?: string
  size?: number
}

/**
 * Recognizable, crisp inline SVG brand marks for every supported Paprika Insights data source.
 * Designed on a 24x24 grid so each logo stays legible at 16px–24px in both light and dark themes.
 */
export function ProviderBrandLogo({ type, size = 16, ...rest }: ProviderBrandLogoProps) {
  const base: SVGProps<SVGSVGElement> = {
    width: size,
    height: size,
    viewBox: "0 0 24 24",
    fill: "none",
    xmlns: "http://www.w3.org/2000/svg",
    "aria-hidden": true,
    ...rest,
  }

  switch (type) {
    case "prometheus":
      // Prometheus iconic flame over torch pedestal
      return (
        <svg {...base}>
          <circle cx="12" cy="12" r="10.2" stroke="#E6522C" strokeWidth="1.8" fill="#E6522C" fillOpacity="0.1" />
          <path
            d="M12 4.6c.4 1.9-1.1 3.1-1.1 4.6 0 .9.6 1.5 1.1 1.9.7-.7 1.3-1.7 1.1-3.1 1.4 1.1 2.4 2.7 2.4 4.5 0 1.7-1.1 3-2.6 3.5h-1.8c-1.5-.5-2.6-1.8-2.6-3.5 0-2.5 2-4.6 3.5-7.9Z"
            fill="#E6522C"
          />
          <rect x="7.4" y="16.4" width="9.2" height="1.6" rx="0.8" fill="#E6522C" />
          <path d="M9.1 19.1h5.8a2.9 2.9 0 0 1-5.8 0Z" fill="#E6522C" />
        </svg>
      )

    case "postgresql":
      // PostgreSQL iconic elephant silhouette
      return (
        <svg {...base}>
          <path
            d="M16.9 5.3c-1.5-.9-3.4-1-4.9-.3-1.5-.7-3.4-.6-4.9.3C5 6.6 4.2 9.4 4.9 12.1c.6 2.2 2.2 3.7 3.7 4.2l.4 2.2c.2 1 1 1.7 2 1.7.8 0 1.4-.4 1.7-1 .3.3.7.4 1.2.4 1 0 1.8-.7 2-1.7l.4-2.1c1.6-.6 3.1-2.1 3.6-4.3.6-2.6-.4-5-2-6.2Z"
            fill="#336791"
          />
          <circle cx="9.6" cy="9.8" r="1.05" fill="#FFFFFF" />
          <path
            d="M13.3 12.2c.2 2.2.3 4.8.9 5.9.3.5.9.5 1.1-.1.3-.9.2-2.6.1-4.1"
            stroke="#FFFFFF"
            strokeWidth="1.4"
            strokeLinecap="round"
          />
          <path
            d="M7.5 7.4c-.9.8-1.4 2.2-1.1 3.6.3 1.2 1 2 1.8 2.4"
            stroke="#BBD7EE"
            strokeWidth="1.15"
            strokeLinecap="round"
          />
        </svg>
      )

    case "mysql":
      // MySQL leaping dolphin silhouette
      return (
        <svg {...base}>
          <path
            d="M19.8 17.7c-1.4-.8-2.9-1.1-4.4-.9-1.2.2-2.3.7-3.3 1.4.4-1.3.4-2.8-.2-4.1-.7-1.4-2-2.4-3.5-2.8-1-.3-2.1-.2-3.2.2 1-1.7 2.4-3.4 4.2-4.4 2.1-1.2 4.7-1.4 6.8-.3 1.3.7 2.2 1.9 2.6 3.3.4 1.3.2 2.7-.3 3.9-.2.6-.1 1.2.3 1.7.4.6 1 1.1 1 2Z"
            fill="#00758F"
          />
          <path
            d="M10.4 7.1c1.3-.9 2.9-1.1 4.4-.6-.9-.9-2.2-1.4-3.6-1.2-1.4.2-2.6 1.1-3.3 2.3.8-.3 1.6-.5 2.5-.5Z"
            fill="#F29111"
          />
          <circle cx="15.8" cy="10.1" r="0.9" fill="#FFFFFF" />
        </svg>
      )

    case "elasticsearch":
      // Elastic stacked geometric arcs emblem
      return (
        <svg {...base}>
          <path d="M5.4 7.7A7.8 7.8 0 0 1 16.3 5.2a3.3 3.3 0 0 1-.8 5.1H6.9a2.2 2.2 0 0 1-1.5-2.6Z" fill="#FEC514" />
          <path d="M4.2 12a2.4 2.4 0 0 1 2.4-2.4h10.8a2.4 2.4 0 1 1 0 4.8H6.6A2.4 2.4 0 0 1 4.2 12Z" fill="#00BFB3" />
          <path d="M18.6 16.3a7.8 7.8 0 0 1-10.9 2.5 3.3 3.3 0 0 1 .8-5.1h8.6a2.2 2.2 0 0 1 1.5 2.6Z" fill="#0077CC" />
          <circle cx="17.8" cy="7.6" r="2.1" fill="#F04E98" />
        </svg>
      )

    case "mongodb":
      // MongoDB iconic leaf mark
      return (
        <svg {...base}>
          <path
            d="M12.2 2.6c-.4.9-5.6 5.2-5.6 10.6 0 3.7 2.4 6.5 4.8 7.5l.6 1.5h.9l.5-1.5c2.4-1 4.7-3.8 4.7-7.5 0-5.4-5.4-9.7-5.9-10.6Z"
            fill="#00A859"
          />
          <path
            d="M12.2 2.6c-.2.5-.2 14.3-.2 18.1 2.4-1 4.7-3.8 4.7-7.5 0-5.4-4-9.7-4.5-10.6Z"
            fill="#13AA52"
          />
          <path d="M12 6.8v14.8" stroke="#E8FFF1" strokeWidth="1.2" strokeLinecap="round" />
        </svg>
      )

    case "clickhouse":
      // ClickHouse iconic 5 vertical bars (yellow with red base on first bar)
      return (
        <svg {...base}>
          <rect x="3.2" y="4.5" width="2.5" height="11.2" rx="0.6" fill="#FFCC01" />
          <rect x="3.2" y="16.3" width="2.5" height="3.2" rx="0.6" fill="#FF0000" />
          <rect x="7.3" y="4.5" width="2.5" height="15" rx="0.6" fill="#FFCC01" />
          <rect x="11.4" y="4.5" width="2.5" height="15" rx="0.6" fill="#FFCC01" />
          <rect x="15.5" y="4.5" width="2.5" height="15" rx="0.6" fill="#FFCC01" />
          <rect x="19.4" y="9.8" width="2.2" height="4.4" rx="0.6" fill="#FFCC01" />
        </svg>
      )

    case "loki":
      // Grafana Loki stacked staggered log bars
      return (
        <svg {...base}>
          <rect x="4" y="5" width="4.2" height="13.5" rx="1" fill="#F2994A" />
          <rect x="9.6" y="8" width="4.2" height="10.5" rx="1" fill="#F5B041" />
          <rect x="15.2" y="11" width="4.8" height="7.5" rx="1" fill="#F7DC6F" />
          <rect x="4" y="19.5" width="16" height="2" rx="1" fill="#E67E22" />
        </svg>
      )

    case "tempo":
      // Grafana Tempo concentric trace radar rings
      return (
        <svg {...base}>
          <circle cx="12" cy="12" r="9" stroke="#7E57C2" strokeWidth="2" strokeDasharray="16 5" />
          <circle cx="12" cy="12" r="5.5" stroke="#9C27B0" strokeWidth="2" strokeDasharray="11 4" />
          <circle cx="12" cy="12" r="2.3" fill="#7E57C2" />
        </svg>
      )

    case "pyroscope":
      // Pyroscope flamegraph stepped horizontal frames
      return (
        <svg {...base}>
          <rect x="3" y="17.5" width="18" height="2.8" rx="0.8" fill="#EF4444" />
          <rect x="4.5" y="13.5" width="15" height="2.8" rx="0.8" fill="#F97316" />
          <rect x="6" y="9.5" width="7.5" height="2.8" rx="0.8" fill="#FB923C" />
          <rect x="14.5" y="9.5" width="4" height="2.8" rx="0.8" fill="#F59E0B" />
          <rect x="8" y="5.5" width="5" height="2.8" rx="0.8" fill="#FACC15" />
        </svg>
      )

    case "opencost":
      // OpenCost hexagonal FinOps allocation badge
      return (
        <svg {...base}>
          <path
            d="M12 2.8 19.8 7.3v9.4L12 21.2 4.2 16.7V7.3L12 2.8Z"
            fill="#0D9488"
            fillOpacity="0.14"
            stroke="#0D9488"
            strokeWidth="1.8"
          />
          <path
            d="M14.3 9.2c-.5-.7-1.3-1-2.3-1-1.3 0-2.2.7-2.2 1.7 0 2.2 4.7 1.4 4.7 4.2 0 1.2-1 2-2.5 2.1-1.2 0-2.1-.4-2.6-1.2M12 6.8v10.4"
            stroke="#0F766E"
            strokeWidth="1.6"
            strokeLinecap="round"
          />
        </svg>
      )

    case "bigquery":
      // Google BigQuery magnifier with analytics bars
      return (
        <svg {...base}>
          <circle cx="10.8" cy="10.8" r="7.2" fill="#4285F4" fillOpacity="0.14" stroke="#4285F4" strokeWidth="1.9" />
          <rect x="7.4" y="10.4" width="1.8" height="3.6" rx="0.4" fill="#4285F4" />
          <rect x="10" y="8.2" width="1.8" height="5.8" rx="0.4" fill="#1A73E8" />
          <rect x="12.6" y="9.5" width="1.8" height="4.5" rx="0.4" fill="#669DF6" />
          <path d="m16.2 16.2 4.1 4.1" stroke="#1A73E8" strokeWidth="2.3" strokeLinecap="round" />
        </svg>
      )

    case "snowflake":
      // Snowflake 6-axis crystal emblem
      return (
        <svg {...base}>
          <path
            d="M12 3v18M4.2 7.5l15.6 9M19.8 7.5l-15.6 9"
            stroke="#29B5E8"
            strokeWidth="1.8"
            strokeLinecap="round"
          />
          <path
            d="M9.8 4.8 12 7l2.2-2.2M9.8 19.2 12 17l2.2 2.2M5.2 10.6l2.8-.6-.6-2.8M18.8 13.4l-2.8.6.6 2.8M18.8 10.6l-2.8-.6.6-2.8M5.2 13.4l2.8.6-.6 2.8"
            stroke="#29B5E8"
            strokeWidth="1.5"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      )

    case "cloudwatch":
      // AWS CloudWatch cloud with metric pulse
      return (
        <svg {...base}>
          <path
            d="M7.2 18.2h10.2a4 4 0 0 0 .7-7.9A5.4 5.4 0 0 0 7.7 8.8 4.4 4.4 0 0 0 7.2 18.2Z"
            fill="#FF9900"
            fillOpacity="0.16"
            stroke="#E67E00"
            strokeWidth="1.7"
            strokeLinejoin="round"
          />
          <path
            d="M7.4 13.8h2.2l1.4-2.8 2 5 1.5-2.2h2.3"
            stroke="#D91B60"
            strokeWidth="1.6"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      )

    case "redis":
      // Redis isometric stacked red diamond emblem
      return (
        <svg {...base}>
          <path d="M12 4.2 20.2 8 12 11.8 3.8 8 12 4.2Z" fill="#DC382D" />
          <path d="M3.8 11.8 12 15.6l8.2-3.8" stroke="#DC382D" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" />
          <path d="M3.8 15.8 12 19.6l8.2-3.8" stroke="#A8241C" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" />
          <circle cx="12" cy="8" r="1.2" fill="#FFFFFF" />
        </svg>
      )

    case "kafka":
      // Apache Kafka connected broker nodes emblem
      return (
        <svg {...base}>
          <path d="M8.5 7.5v9M8.5 12l6.2-3.8M8.5 12l6.2 3.8" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" />
          <circle cx="8.5" cy="5.5" r="2.2" fill="currentColor" />
          <circle cx="8.5" cy="12" r="2.5" fill="currentColor" />
          <circle cx="8.5" cy="18.5" r="2.2" fill="currentColor" />
          <circle cx="16.5" cy="7.5" r="2.3" stroke="currentColor" strokeWidth="1.8" fill="none" />
          <circle cx="16.5" cy="16.5" r="2.3" stroke="currentColor" strokeWidth="1.8" fill="none" />
        </svg>
      )

    case "datadog":
      // Datadog purple telemetry shield emblem
      return (
        <svg {...base}>
          <path
            d="M12 3 19.5 6.2v5.9c0 4.4-3.1 7.8-7.5 9-4.4-1.2-7.5-4.6-7.5-9V6.2L12 3Z"
            fill="#632CA6"
            fillOpacity="0.16"
            stroke="#632CA6"
            strokeWidth="1.8"
            strokeLinejoin="round"
          />
          <path
            d="M8.5 12.6 10.6 9.8l2.4 4.2 1.8-2.4 1.3 1"
            stroke="#632CA6"
            strokeWidth="1.8"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      )

    case "influxdb":
      // InfluxDB faceted isometric cube
      return (
        <svg {...base}>
          <polygon points="12,3 20,7.5 12,12 4,7.5" fill="#22ADF6" />
          <polygon points="4,7.5 12,12 12,21 4,16.5" fill="#0284C7" />
          <polygon points="20,7.5 12,12 12,21 20,16.5" fill="#7C3AED" fillOpacity="0.82" />
        </svg>
      )

    case "jaeger":
      // Jaeger distributed tracing compass/wing badge
      return (
        <svg {...base}>
          <circle cx="12" cy="12" r="8.8" stroke="#0284C7" strokeWidth="1.8" fill="#0284C7" fillOpacity="0.1" />
          <path d="M7.5 15.2 12 6.8l4.5 8.4-4.5-2.1-4.5 2.1Z" fill="#0284C7" />
        </svg>
      )

    case "uptime":
      // Synthetic probe global pulse
      return (
        <svg {...base}>
          <circle cx="12" cy="12" r="8.8" stroke="#16A34A" strokeWidth="1.8" fill="#16A34A" fillOpacity="0.1" />
          <path
            d="M6.2 12.2h3.1l1.7-4.1 2.2 8 1.6-3.9h3"
            stroke="#16A34A"
            strokeWidth="1.8"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      )

    case "mock":
      // Synthetic Lab flask
      return (
        <svg {...base}>
          <path
            d="M9.5 4.2h5M10.5 4.2v4.3L6.1 17a2 2 0 0 0 1.8 2.9h8.2a2 2 0 0 0 1.8-2.9l-4.4-8.5V4.2"
            stroke="currentColor"
            strokeWidth="1.7"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
          <path d="M8.2 14.5h7.6l1.3 2.5a1 1 0 0 1-.9 1.5H7.8a1 1 0 0 1-.9-1.5l1.3-2.5Z" fill="currentColor" fillOpacity="0.22" />
        </svg>
      )

    default:
      // Generic database cylinder fallback
      return (
        <svg {...base}>
          <ellipse cx="12" cy="6.2" rx="6.8" ry="2.6" stroke="currentColor" strokeWidth="1.7" />
          <path d="M5.2 6.2v11.6c0 1.4 3 2.6 6.8 2.6s6.8-1.2 6.8-2.6V6.2" stroke="currentColor" strokeWidth="1.7" />
          <path d="M5.2 12c0 1.4 3 2.6 6.8 2.6s6.8-1.2 6.8-2.6" stroke="currentColor" strokeWidth="1.5" />
        </svg>
      )
  }
}
