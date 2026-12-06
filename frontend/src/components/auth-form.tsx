"use client";
import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useQueryClient } from "@tanstack/react-query";
import {
  ArrowRight,
  Code2,
  Eye,
  EyeOff,
  Loader2,
  Terminal,
} from "lucide-react";
import { send } from "@/lib/api";
import { Button } from "./ui/button";
import { isPreview } from "@/lib/runtime";
const encoder = new TextEncoder();
type Field = "login" | "password";
type FieldErrors = Partial<Record<Field, string>>;

export default function AuthForm({ staff = false }: { staff?: boolean }) {
  const router = useRouter();
  const client = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({});
  const [show, setShow] = useState(false);
  function fieldProps(field: Field) {
    return {
      "aria-invalid": !!fieldErrors[field],
      "aria-describedby": fieldErrors[field] ? `${field}-error` : undefined,
    };
  }

  function fieldError(field: Field) {
    return (
      fieldErrors[field] && (
        <p id={`${field}-error`} className="auth-field-error" role="alert">
          {fieldErrors[field]}
        </p>
      )
    );
  }

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || isPreview) return;
    setError("");
    const formElement = event.currentTarget;
    const form = new FormData(formElement);
    const errors: FieldErrors = {};
    const login = String(form.get("login") || "").trim();
    const password = String(form.get("password") || "");
    const loginLimit = staff ? 100 : 72;
    if (!login) errors.login = "Введите логин.";
    else if (/[\p{White_Space}\p{Cc}]/u.test(login))
      errors.login = "Проверьте, что в логине нет пробелов.";
    else if (encoder.encode(login).byteLength > loginLimit)
      errors.login = `Логин должен занимать до ${loginLimit} байт.`;
    if (!password) errors.password = "Введите пароль.";
    else if (encoder.encode(password).byteLength > 72)
      errors.password = "Пароль должен занимать до 72 байт.";
    setFieldErrors(errors);
    const invalid = Object.entries(errors).find(([, message]) => message);
    if (invalid) {
      const field = formElement.elements.namedItem(invalid[0]);
      if (field instanceof HTMLElement) field.focus();
      return;
    }
    setBusy(true);
    try {
      await send(staff ? "/auth/staff/login" : "/auth/login", {
        login,
        password,
      });
      client.clear();
      router.replace("/");
      router.refresh();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="auth-page">
      <aside className="auth-story">
        <Link href="/login" className="brand">
          <span className="brand-icon">
            <Code2 size={24} />
          </span>
          NEXCODE<span className="brand-dot">®</span>
        </Link>
        <div>
          <span className="hero-label">
            <span />
            ВАШ СЛЕДУЮЩИЙ ШАГ В PYTHON
          </span>
          <h1>
            Навык приходит
            <br />с <em>практикой.</em>
          </h1>
          <p>
            Ваш код. Ваш прогресс.
            <br />
            Одна платформа для новых открытий.
          </p>
          <div className="auth-code">
            <Terminal size={18} />
            <code>&gt;&gt;&gt; print(&quot;Hello, future!&quot;)</code>
            <span>Hello, future!</span>
          </div>
        </div>
        <small>Продолжайте обучение с любого компьютера в аудитории.</small>
      </aside>
      <main className="auth-main">
        <span className="auth-top-note">
          PYTHON WORKSPACE<span>01 / ∞</span>
        </span>
        <div className="auth-form-wrap">
          <span className="auth-kicker">
            {staff ? "СЛУЖЕБНЫЙ ДОСТУП" : "ДАВАЙТЕ ПИСАТЬ КОД"}
          </span>
          <h2>{staff ? "Вход для сотрудников" : "Вход для студентов"}</h2>
          <p>
            {staff
              ? "Вход для преподавателя и администратора. Учётную запись настраивает администратор."
              : "Введите свой логин и пароль. Если вы входите впервые, начальный пароль совпадает с логином."}
          </p>
          <form
            noValidate
            onSubmit={submit}
            onChange={(event) => {
              const control: EventTarget = event.target;
              if (
                !(
                  control instanceof HTMLInputElement ||
                  control instanceof HTMLSelectElement
                )
              )
                return;
              const field = control.name;
              setFieldErrors((values) => ({
                ...values,
                [field]: undefined,
              }));
              setError("");
            }}
          >
            <label>
              Логин
              <input
                name="login"
                {...fieldProps("login")}
                autoComplete="username"
                required
                placeholder={staff ? "Логин сотрудника" : "Логин студента"}
              />
            </label>
            {fieldError("login")}
            <label>
              Пароль
              <div className="password-field">
                <input
                  name="password"
                  {...fieldProps("password")}
                  aria-label="Пароль"
                  type={show ? "text" : "password"}
                  autoComplete="current-password"
                  required
                  placeholder="Введите пароль"
                />
                <button
                  type="button"
                  aria-label={show ? "Скрыть пароль" : "Показать пароль"}
                  onClick={() => setShow(!show)}
                >
                  {show ? <EyeOff size={17} /> : <Eye size={17} />}
                </button>
              </div>
            </label>
            {fieldError("password")}
            {error && (
              <div className="form-error" role="alert">
                {error}
              </div>
            )}
            <Button type="submit" disabled={isPreview || busy}>
              {busy && <Loader2 size={17} className="spin" />}Войти
              <ArrowRight size={17} />
            </Button>
          </form>
          {isPreview && (
            <div className="preview-login">
              <p>
                Опубликован предварительный просмотр интерфейса. Вход и
                сохранение данных появятся после подключения сервера.
              </p>
              <Button asChild variant="secondary">
                <Link href="/">Посмотреть интерфейс</Link>
              </Button>
            </div>
          )}
          <Link className="back-login" href={staff ? "/login" : "/staff/login"}>
            {staff
              ? "Вход для студентов"
              : "Вход для преподавателя и администратора"}
          </Link>
          <div className="auth-privacy">
            <span />
            <p>
              {staff
                ? "Служебные аккаунты защищены паролем."
                : "Сессия сохраняется до окончания семестра."}
              <br />
              {staff
                ? "Если доступ потерян, обратитесь к администратору."
                : "На общем компьютере нажимайте «Выйти» после занятия."}
            </p>
          </div>
        </div>
        <footer>
          NEXCODE<span>Практика. Обратная связь. Результат.</span>
        </footer>
      </main>
    </div>
  );
}
