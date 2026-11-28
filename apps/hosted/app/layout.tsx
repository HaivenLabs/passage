import type { Metadata } from "next";
import "@haiven/design-tokens/css";
import "./globals.css";

export const metadata: Metadata = {
  title: { default: "Passage — your Haiven account", template: "%s · Passage" },
  description: "One secure account for every Haiven product.",
};

export default function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="en" data-haiven-product="passage">
      <body>{children}</body>
    </html>
  );
}
