import type { Metadata } from "next"
import { Barlow, Barlow_Condensed, JetBrains_Mono } from "next/font/google"
import "./globals.css"
import { Nav } from "@/components/layout/nav"
import { AuthProvider } from "@/lib/auth-context"
import { ConnectionProvider } from "@/lib/connection-context"
import { FleetStreamBridge } from "@/lib/fleet-stream-bridge"
import { QueryProvider } from "@/lib/query-provider"
import { ThemeSync } from "@/lib/theme"
import { themeScript } from "@/lib/theme-script"

const barlow = Barlow({
  variable: "--font-sans",
  subsets: ["latin"],
  weight: ["400", "500", "600"],
})

const barlowCondensed = Barlow_Condensed({
  variable: "--font-cond",
  subsets: ["latin"],
  weight: ["400", "500", "600", "700"],
})

const jetbrainsMono = JetBrains_Mono({
  variable: "--font-mono",
  subsets: ["latin"],
  weight: ["400", "500"],
})

export const metadata: Metadata = {
  title: {
    template: "%s | Paprika",
    default: "Paprika",
  },
  description:
    "Kubernetes-native application delivery platform.",
}

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode
}>) {
  return (
    <html
      lang="en"
      className={`${barlow.variable} ${barlowCondensed.variable} ${jetbrainsMono.variable} h-full antialiased`}
      // The script below sets data-theme before React sees the page.
      suppressHydrationWarning
    >
      <head>
        <script dangerouslySetInnerHTML={{ __html: themeScript }} />
      </head>
      <body className="min-h-full flex flex-col">
        <ThemeSync />
        <AuthProvider>
          <ConnectionProvider>
            <QueryProvider>
              <FleetStreamBridge />
              <Nav />
              <div className="flex-1">{children}</div>
            </QueryProvider>
          </ConnectionProvider>
        </AuthProvider>
      </body>
    </html>
  )
}
