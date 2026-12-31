import "./post.css";

/** 記事の本文。中身は自分で書いた Markdown を管理画面のエディタが変換したもの（生の HTML は通さない） */
export function PostContent({ html }: { html: string }) {
  return <div className="post" dangerouslySetInnerHTML={{ __html: html }} />;
}
