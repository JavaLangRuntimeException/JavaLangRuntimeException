import { useRequireSession } from "@/entities/session";
import { PostList } from "@/features/post-editor";
import { withEnvTitle } from "@/shared/config/site";
import { useT } from "@/shared/lib/i18n";
import { AdminLoading, AdminShell } from "@/widgets/admin-shell";

/** blogs.taramanji.com/admin（技術ブログの記事の一覧） */
export default function BlogAdminPage() {
  const { user, isLoading } = useRequireSession();
  const t = useT();
  if (isLoading || !user) return <AdminLoading />;
  return (
    <>
      <title>{withEnvTitle("taramanji Times admin")}</title>
      <AdminShell title={t({ ja: "ブログの管理", en: "Blog admin" })} email={user.email} crossLink={{ href: "/", label: t({ ja: "ブログを見る", en: "View blog" }) }}>
        <PostList />
      </AdminShell>
    </>
  );
}
