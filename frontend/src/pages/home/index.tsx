import { AffiliationBadges } from "@/widgets/affiliations";
import { Certifications } from "@/widgets/certifications";
import { ConnpassEventCards } from "@/widgets/connpass-events";
import { NavCards } from "@/widgets/nav-cards";
import { OrcidWorks } from "@/widgets/orcid-works";
import { ProfileHero } from "@/widgets/profile";
import { SectionToc } from "@/widgets/section-toc";
import { PublishedArticles } from "@/widgets/published-articles";
import { SkillBadges } from "@/widgets/skills";
import { Link } from "react-router";
import { buttonStyles } from "@/components/base/buttons/button";
import { personDescription, personTitle } from "@/entities/profile";
import { withEnvTitle } from "@/shared/config/site";
import { PageContainer } from "@/shared/ui/layout";
import { useT } from "@/shared/lib/i18n";
import { cx } from "@/utils/cx";

export default function HomePage() {
  const t = useT();
  return (
    <PageContainer className="flex flex-col gap-4">
      <title>{withEnvTitle(personTitle)}</title>
      <meta name="description" content={personDescription} />
      <link rel="canonical" href="https://taramanji.com/" />
      <ProfileHero />
      <div>
        <NavCards
          items={[
            { href: "/link", title: "Links", description: t({ ja: <>プロフィール・SNSのリンク一覧</>, en: <>Profile and social links</> }) },
            { href: "/location", title: "Work Spot", description: t({ ja: <>勤務場所の予定<br />今日以降の勤務予定地を確認</>, en: <>Work schedule<br />See where I will be working</> }) },
            { href: "/contact", title: "Contact", description: t({ ja: <>お問い合わせフォーム<br />ご質問・ご相談はこちらから</>, en: <>Contact form<br />Send questions or requests here</> }) },
            { href: "/reserve", title: "Ask Me", description: t({ ja: <>ご相談・面談予約ページ<br />ご希望の日時を選択してください</>, en: <>Book a meeting<br />Pick a date and time that suits you</> }) },
          ]}
        />
      </div>
      <SectionToc
        items={[
          { id: "affiliation", label: "Affiliation" },
          { id: "events", label: "Organized Events" },
          { id: "certifications", label: "Certification" },
          { id: "publications", label: "Publications" },
          { id: "articles", label: "Published Articles" },
          { id: "skills", label: "Skill Set" },
        ]}
      />
      <div className="flex flex-col">
        <AffiliationBadges />
        <ConnpassEventCards />
        <Certifications />
        <OrcidWorks />
        <PublishedArticles />
        <SkillBadges />
      </div>
      {/* ページの最後: このサイトのサーバーの構成（図とパケットの動き）へ */}
      <div className="flex justify-center border-t border-separator-border pt-10 pb-4">
        <Link to="/architecture" className={cx(buttonStyles.base, buttonStyles.size.medium, buttonStyles.variant.secondary, "px-4")}>
          <span className={buttonStyles.label.medium}>{t({ ja: "このサーバーの構成を見る", en: "How this server works" })}</span>
        </Link>
      </div>
    </PageContainer>
  );
}
