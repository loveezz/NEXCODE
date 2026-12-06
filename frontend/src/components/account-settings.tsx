"use client";
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { send } from "@/lib/api";
import { useUser } from "./shell";
import { Button } from "./ui/button";

export default function AccountSettings() {
  const { data: user } = useUser();
  const client = useQueryClient();
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  if (user?.role !== "student") return <p>Настройки доступны учащимся.</p>;

  async function changePassword(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const form = event.currentTarget;
    const data = new FormData(form);
    const current = String(data.get("current_password") || "");
    const next = String(data.get("new_password") || "");
    const confirmation = String(data.get("confirm_password") || "");
    setError("");
    setSaved(false);
    const bytes = new TextEncoder().encode(next).length;
    if (next !== confirmation) {
      setError("Новый пароль и подтверждение должны совпадать.");
      return;
    }
    if (bytes < 10 || bytes > 72 || next === current || next === user?.login) {
      setError(
        "Новый пароль должен занимать от 10 до 72 байт и отличаться от текущего пароля и логина.",
      );
      return;
    }
    setBusy(true);
    try {
      await send(
        "/auth/password",
        {
          current_password: current,
          new_password: next,
          confirm_password: confirmation,
        },
        "PUT",
      );
      form.reset();
      setSaved(true);
      await client.invalidateQueries({ queryKey: ["me"] });
    } catch (problem) {
      setError((problem as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div>
      <div className="page-heading">
        <div>
          <h1>Настройки аккаунта</h1>
          <p>
            {user.full_name} · {user.group_name} · Логин {user.login}
          </p>
        </div>
      </div>
      <section className="identity-card account-settings">
        <h2>Изменить пароль</h2>
        {user.initial_password && (
          <p>Замените начальный пароль, чтобы защитить аккаунт.</p>
        )}
        <form className="account-form" onSubmit={changePassword}>
          <label>
            Текущий пароль
            <input
              name="current_password"
              type="password"
              autoComplete="current-password"
              required
            />
          </label>
          <label>
            Новый пароль
            <input
              name="new_password"
              type="password"
              autoComplete="new-password"
              required
              aria-describedby="password-length"
            />
          </label>
          <small id="password-length">От 10 до 72 байт.</small>
          <label>
            Подтверждение нового пароля
            <input
              name="confirm_password"
              type="password"
              autoComplete="new-password"
              required
            />
          </label>
          {error && (
            <p role="alert" className="form-error">
              {error}
            </p>
          )}
          {saved && <p role="status">Пароль изменён.</p>}
          <Button type="submit" disabled={busy}>
            Сохранить пароль
          </Button>
        </form>
      </section>
    </div>
  );
}
