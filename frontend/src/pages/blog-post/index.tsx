import { useQuery } from "@tanstack/react-query";
import { useParams } from "react-router";
import { NotFoundPage } from "@/shared/ui/not-found";
import { findPost, loadPostBody } from "@/entities/post";
import { PostArticle } from "@/widgets/post-article";
import { withEnvTitle } from "@/shared/config/site";
import { loadChunk } from "@/shared/lib/stale-chunk";
import { Skeleton } from "@/shared/ui/layout";

export default function BlogPostPage() {
  const { slug } = useParams();
  const post = findPost(slug);
  const { data: body } = useQuery({
    queryKey: ["post", slug],
    queryFn: () => loadChunk(() => loadPostBody(slug!)),
    enabled: post !== undefined,
    staleTime: Infinity,
  });
  if (!post) return <NotFoundPage />;
  return (
    <>
      <title>{withEnvTitle(`${post.title} | taramanji blog`)}</title>
      <PostArticle post={post} body={body ?? null} fallback={<Skeleton className="h-96" />} />
    </>
  );
}
