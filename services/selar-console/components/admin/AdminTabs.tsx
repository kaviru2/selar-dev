"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";

const TABS = [
  { href: "/admin", label: "Overview", match: (p: string) => p === "/admin" },
  { href: "/admin/users", label: "Users", match: (p: string) => p.startsWith("/admin/users") },
  { href: "/admin/quizzes", label: "Quizzes", match: (p: string) => p.startsWith("/admin/quiz") },
];

// Shown only when the API has the design workshop enabled (docs/WORKSHOP.md).
const WORKSHOP_TAB = { href: "/admin/workshop", label: "Workshop", match: (p: string) => p.startsWith("/admin/workshop") };

export function AdminTabs({ workshop = false }: { workshop?: boolean }) {
  const pathname = usePathname() || "";
  const tabs = workshop ? [...TABS, WORKSHOP_TAB] : TABS;
  return (
    <>
      {tabs.map((t) => (
        <Link key={t.href} href={t.href} className={t.match(pathname) ? "on" : ""} aria-current={t.match(pathname) ? "page" : undefined}>
          {t.label}
        </Link>
      ))}
    </>
  );
}
