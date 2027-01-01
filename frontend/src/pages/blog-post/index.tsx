import { useQuery } from "@tanstack/react-query";
import { useParams } from "react-router";
import { fetchPost } from "@/entities/post";
import { PostArticle } from "@/widgets/post-article";
import { withEnvTitle } from "@/shared/config/site";
import { useT } from "@/shared/lib/i18n";
import { PageContainer, Skeleton } from "@/shared/ui/layout";
import { NotFoundPage } from "@/shared/ui/not-found";

export default function BlogPostPage() {
  const t = useT();
  const { slug = "" } = useParams();
  const { data: post, isPending, isError } = useQuery({ queryKey: ["post", slug], queryFn: () => fetchPost(slug) });
  if (isPending || isError) {
    return (
      <PageContainer>
        {isPending ? <Skeleton className="h-96" /> : <p role="alert" className="prose-ja">{t({ ja: "記事を読み込めませんでした。", en: "Could not load this post." })}</p>}
      </PageContainer>
    );
  }
  if (!post) return <NotFoundPage />;
  return (
    <>
      <title>{withEnvTitle(`${post.title} | taramanji Times`)}</title>
      <PostArticle post={post} />
    </>
  );
}
