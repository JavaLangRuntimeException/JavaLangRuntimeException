import type { ReactNode } from "react";
import { cx } from "@/utils/cx";
import { useT, type L10n } from "@/shared/lib/i18n";
import type { PostState } from "../api/posts";

export const LIST_PATH = "/admin";
export const editPath = (slug: string) => `/admin/posts/${slug}`;

export const messageOf = (e: unknown) => (e instanceof Error ? e.message : String(e));
export const today = () => new Date().toLocaleDateString("sv-SE", { timeZone: "Asia/Tokyo" });

const STATES: Record<PostState, { label: L10n; className: string }> = {
  draft: { label: { ja: "下書き", en: "Draft" }, className: "text-text-secondary" },
  published: { label: { ja: "公開中", en: "Published" }, className: "text-accent-300" },
  changed: { label: { ja: "公開中（未反映の変更あり）", en: "Published (unpublished changes)" }, className: "text-text-primary" },
};

export function StateLabel({ state }: { state: PostState }) {
  const t = useT();
  return <span className={cx("text-body-2-medium whitespace-nowrap", STATES[state].className)}>{t(STATES[state].label)}</span>;
}

export function ErrorText({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="text-body-2-regular break-words text-text-error-primary">
      {children}
    </p>
  );
}

export const linkClass = "rounded text-accent-300 underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-border-focus-ring";
