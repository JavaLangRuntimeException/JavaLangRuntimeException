import { useEffect, useState } from "react";
import { useNavigate } from "react-router";
import { useSession } from "../api/use-session";

/**
 * 管理画面: セッションがなければログイン画面へ（旧 middleware / useSession のリダイレクトと同じ）。
 * keepOpen なら、一度入れたあとは期限が切れても移動しない（書いている途中の内容を失わないように）
 */
export function useRequireSession({ keepOpen = false }: { keepOpen?: boolean } = {}) {
  const session = useSession();
  const navigate = useNavigate();
  const [entered, setEntered] = useState(session.user);
  if (keepOpen && session.user && session.user !== entered) setEntered(session.user);
  const user = session.user ?? (keepOpen ? entered : null);
  useEffect(() => {
    if (!session.isLoading && !user) navigate("/admin/login", { replace: true });
  }, [session.isLoading, user, navigate]);
  return { ...session, user };
}
