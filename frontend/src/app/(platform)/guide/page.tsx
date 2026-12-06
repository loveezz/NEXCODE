import Link from "next/link";
import { ArrowUpRight, CheckCheck, Cloud, Code2, Terminal } from "lucide-react";
export const metadata = { title: "Как пользоваться" };
export default function Page() {
  return (
    <article className="guide">
      <div className="eyebrow">КОРОТКИЙ МАРШРУТ</div>
      <h1>Ваше пространство для практики</h1>
      <p className="guide-lead">
        Откройте упражнение, напишите решение и узнайте, как оно работает.
      </p>
      <div className="guide-steps">
        {[
          {
            icon: Code2,
            title: "01. Выберите задачу",
            text: "В каталоге — четыре работы из документов practice, 72 задания с исходной нумерацией. Оригиналы DOCX доступны в карточках лабораторных.",
          },
          {
            icon: Terminal,
            title: "02. Проверьте идею",
            text: "Для программ используйте Python и кнопку «Запустить». Учебные файлы читаются и записываются через open() в отдельной памяти запуска. Для блок-схем прикрепите фото или скриншот. Текстовые ответы пишите в редакторе.",
          },
          {
            icon: CheckCheck,
            title: "03. Отправьте решение",
            text: "«Запустить» проверяет работу программы. «Отправить на проверку» передаёт решение преподавателю. Комментарии и оценка появятся в задании и истории отправок.",
          },
          {
            icon: Cloud,
            title: "04. Продолжите позже",
            text: "Черновик сохраняется после двух секунд без изменений. Дождитесь отметки «Черновик сохранён». Все отправки остаются в истории.",
          },
        ].map((s) => (
          <section key={s.title}>
            <s.icon size={25} />
            <div>
              <h2>{s.title}</h2>
              <p>{s.text}</p>
            </div>
          </section>
        ))}
      </div>
      <div className="guide-note">
        <strong>Об учебном каталоге</strong>
        <p>
          Задания взяты из четырёх документов в папке practice. Технический
          формат ввода и вывода указан отдельно от исходного условия. Автотесты
          NEXCODE — внутренний механизм платформы, а не официальные критерии
          оценивания кафедры.
        </p>
      </div>
      <Link className="text-link" href="/labs">
        Открыть лабораторные
        <ArrowUpRight size={16} />
      </Link>
    </article>
  );
}
