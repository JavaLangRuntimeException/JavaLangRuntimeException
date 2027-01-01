import { useState } from "react";
import { ButtonLink } from "@/components/base/buttons/button";
import { certifications, CREDLY_PROFILE_URL, type Certification } from "@/entities/certification";
import { useT } from "@/shared/lib/i18n";
import { Dialog } from "@/shared/ui/dialog";
import { Section } from "@/shared/ui/layout";
import { DecodeReveal } from "@/shared/ui/motion";
import { cx } from "@/utils/cx";

/** カードを押すと開く詳細（所属のポップアップと同じ作り）。認定証と、公式サイト・Credly へのリンク */
function CertificationDialog({ cert, onClose }: { cert: Certification | null; onClose: () => void }) {
  const t = useT();
  const linkProps = { target: "_blank", rel: "noopener noreferrer", variant: "secondary" } as const;
  return (
    <Dialog
      isOpen={cert !== null}
      onOpenChange={(open) => !open && onClose()}
      size={cert?.certificate ? "large" : "medium"}
      title={
        cert && (
          <span className="flex flex-col gap-1">
            <span>{t(cert.name)}</span>
            <span className="text-caption-1-medium text-text-tertiary">{t(cert.issuer)}</span>
            {cert.achieved && <span className="meta text-caption-1-regular text-text-secondary">{t(cert.achieved)}</span>}
            <span className={cx("mt-2 block h-[3px] w-full rounded-full", cert.color)} aria-hidden />
          </span>
        )
      }
      footer={
        cert && (
          <>
            {cert.credly && (
              <ButtonLink href={cert.credly} {...linkProps}>
                {t({ ja: "Credly で見る", en: "View on Credly" })}
              </ButtonLink>
            )}
            <ButtonLink href={cert.href} {...linkProps}>
              {t({ ja: "公式サイトを見る", en: "Visit official site" })}
            </ButtonLink>
          </>
        )
      }
    >
      {cert && (
        <div className="flex flex-col gap-4">
          <p className="text-body-regular text-text-secondary">{t(cert.description)}</p>
          {cert.certificate && (
            // 認定証は PDF（横長のレター判）から書き出した画像。ダウンロードさせずにその場で見せる
            <img
              src={cert.certificate}
              alt={t({ ja: `${t(cert.name)} の認定証`, en: `Certificate of ${t(cert.name)}` })}
              width={1650}
              height={1275}
              className="h-auto w-full rounded-lg border border-separator-border"
            />
          )}
        </div>
      )}
    </Dialog>
  );
}

/** 取得した資格。先頭に Credly のプロフィール、カードを押すと詳細（認定証・公式ページ・Credly）を開く */
export function Certifications() {
  const t = useT();
  const [selected, setSelected] = useState<Certification | null>(null);
  return (
    <Section
      id="certifications"
      title="Certification"
      titleAside={
        // 見出しの横の Credly も、中身と同じく文字が記号から定まって出る
        <DecodeReveal className="shrink-0">
          <a
            href={CREDLY_PROFILE_URL}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={t({ ja: "Credly で取得したバッジを見る", en: "See my badges on Credly" })}
            className="group flex shrink-0 items-center gap-2 rounded-full font-mono text-[0.875rem] text-text-secondary outline-none transition-colors hover:text-text-primary focus-visible:ring-2 focus-visible:ring-border-focus-ring"
          >
            {/* ロゴは黒い画像のため、明るい丸の上に置く（トップの SNS と同じ） */}
            <span className="lift flex size-9 shrink-0 items-center justify-center rounded-full bg-text-primary">
              <img src="/credly_home.svg" alt="" className="size-5 object-contain" />
            </span>
            <span className="underline decoration-separator-border underline-offset-[6px] transition-colors group-hover:decoration-accent-400">{t({ ja: "Credly(資格のバッジ)", en: "Credly (certification badges)" })}</span>
          </a>
        </DecodeReveal>
      }
    >
      <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
        {certifications.map((c) => (
          <li key={c.href}>
            <button
              type="button"
              onClick={() => setSelected(c)}
              aria-haspopup="dialog"
              className="lift relative isolate flex h-full w-full cursor-pointer flex-col gap-1 overflow-hidden rounded-lg border border-separator-border bg-background-primary-default px-4 py-3.5 ps-5 text-start outline-none hover:border-border-button-hover focus-visible:ring-2 focus-visible:ring-border-focus-ring"
            >
              <span className={cx("absolute inset-y-0 start-0 w-1", c.color)} aria-hidden />
              {/* バッジは右下に薄く敷く（文字より後ろ。読みやすさを優先） */}
              {c.badge && (
                <img
                  src={c.badge}
                  alt=""
                  aria-hidden
                  loading="lazy"
                  className="pointer-events-none absolute -bottom-6 -end-4 -z-10 h-36 w-auto select-none opacity-[0.12]"
                />
              )}
              <span className="text-body-semibold text-text-primary">{t(c.name)}</span>
              <span className="meta text-caption-1-regular text-text-tertiary">{t(c.issuer)}</span>
              {c.achieved && <span className="meta text-caption-1-regular text-text-secondary">{t(c.achieved)}</span>}
              <span className="mt-1 text-caption-1-regular text-text-secondary">{t(c.description)}</span>
            </button>
          </li>
        ))}
      </ul>
      <CertificationDialog cert={selected} onClose={() => setSelected(null)} />
    </Section>
  );
}
