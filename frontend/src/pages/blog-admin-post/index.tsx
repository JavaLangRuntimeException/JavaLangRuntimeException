import { useParams } from "react-router";
import { useRequireSession } from "@/entities/session";
import { PostEditor } from "@/features/post-editor";
import { withEnvTitle } from "@/shared/config/site";
import { useT } from "@/shared/lib/i18n";
import { AdminLoading, AdminShell } from "@/widgets/admin-shell";

/** blogs.taramanji.com/admin/posts/<名前>（記事を書く） */
export default function BlogAdminPostPage() {
  const { slug = "" } = useParams();
  // 書いている途中でログインの期限が切れても、画面を閉じない（保存できていない分が消えるため）
  const { user, isLoading } = useRequireSession({ keepOpen: true });
  const t = useT();
  if (isLoading || !user) return <AdminLoading />;
  return (
    <>
      <title>{withEnvTitle(`${slug} | taramanji Times admin`)}</title>
      <AdminShell title={t({ ja: "ブログの管理", en: "Blog admin" })} email={user.email} crossLink={{ href: "/", label: t({ ja: "ブログを見る", en: "View blog" }) }}>
        <PostEditor key={slug} slug={slug} />
      </AdminShell>
    </>
  );
}
