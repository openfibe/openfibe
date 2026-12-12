import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { vi } from "vitest";
import { AnsweredCard, QuestionCard, parseGiven } from "./QuestionCard";
import type { Question } from "../api/models";

const single: Question = {
  question: "How should the limiter fail?",
  kind: "single",
  options: [
    { label: "Return an error", description: "callers see it", recommended: true },
    { label: "Ignore", description: "keeps going" },
  ],
};
const multi: Question = { question: "Which files?", kind: "multi", options: [{ label: "a.go" }, { label: "b.go" }, { label: "c.go" }] };
const text: Question = { question: "Name the flag", kind: "text" };

function setup(questions: Question[]) {
  const onAnswer = vi.fn().mockResolvedValue(undefined);
  const onDecline = vi.fn().mockResolvedValue(undefined);
  render(<QuestionCard card={7} questions={questions} onAnswer={onAnswer} onDecline={onDecline} />);
  return { onAnswer, onDecline };
}

// Один вариант: радиокнопки, последним — «свой ответ» с текстовым полем.
test("a single-choice question uses radio buttons with an own answer last", async () => {
  const { onAnswer } = setup([single]);
  const group = screen.getByRole("group", { name: single.question });
  const radios = within(group).getAllByRole("radio");
  expect(radios).toHaveLength(3);
  expect(radios[2].closest("label")!.textContent).toContain("Your own answer");
  // Пояснения и рекомендация видны без наведения.
  expect(group.textContent).toContain("(recommended)");
  expect(group.textContent).toContain("callers see it");
  await userEvent.click(radios[1]);
  await userEvent.click(screen.getByRole("button", { name: "Answer" }));
  expect(onAnswer).toHaveBeenCalledWith(7, [{ Selected: [1], Text: "" }]);
});

test("typing an own answer to a single-choice question replaces the option", async () => {
  const { onAnswer } = setup([single]);
  await userEvent.click(screen.getAllByRole("radio")[0]);
  await userEvent.type(screen.getByRole("textbox", { name: `Your own answer to: ${single.question}` }), "log and retry");
  expect((screen.getAllByRole("radio")[2] as HTMLInputElement).checked).toBe(true);
  expect((screen.getAllByRole("radio")[0] as HTMLInputElement).checked).toBe(false);
  await userEvent.click(screen.getByRole("button", { name: "Answer" }));
  expect(onAnswer).toHaveBeenCalledWith(7, [{ Selected: [], Text: "log and retry" }]);
});

// Несколько вариантов: чекбоксы, свой ответ сочетается с отмеченными.
test("a multi-choice question uses checkboxes and combines them with an own answer", async () => {
  const { onAnswer } = setup([multi]);
  const boxes = screen.getAllByRole("checkbox");
  expect(boxes).toHaveLength(3);
  await userEvent.click(boxes[2]);
  await userEvent.click(boxes[0]);
  await userEvent.type(screen.getByRole("textbox", { name: `Your own answer to: ${multi.question}` }), "d.go");
  await userEvent.click(screen.getByRole("button", { name: "Answer" }));
  expect(onAnswer).toHaveBeenCalledWith(7, [{ Selected: [0, 2], Text: "d.go" }]);
});

// Несколько вопросов: все видны, сколько осталось, отправка недоступна до ответа на каждый.
test("three questions are all shown and sending waits for every answer", async () => {
  const { onAnswer } = setup([single, multi, text]);
  expect(screen.getAllByRole("group")).toHaveLength(3);
  const send = screen.getByRole("button", { name: "Answer" });
  expect(screen.getByText("3 of 3 left")).toBeTruthy();
  expect((send as HTMLButtonElement).disabled).toBe(true);
  await userEvent.click(screen.getAllByRole("radio")[0]);
  await userEvent.click(screen.getAllByRole("checkbox")[1]);
  expect(screen.getByText("1 of 3 left")).toBeTruthy();
  expect((send as HTMLButtonElement).disabled).toBe(true);
  await userEvent.type(screen.getByRole("textbox", { name: `Answer to: ${text.question}` }), "--fast");
  expect(screen.getByText("All answered")).toBeTruthy();
  await userEvent.click(send);
  expect(onAnswer).toHaveBeenCalledWith(7, [
    { Selected: [0], Text: "" },
    { Selected: [1], Text: "" },
    { Selected: [], Text: "--fast" },
  ]);
});

// Карточка целиком с клавиатуры: Tab, стрелки, пробел, ввод текста, Enter.
test("the card works from the keyboard alone", async () => {
  const { onAnswer } = setup([single, multi]);
  const user = userEvent.setup();
  await user.tab(); // первая радиокнопка
  expect(document.activeElement).toBe(screen.getAllByRole("radio")[0]);
  await user.keyboard("{ArrowDown}"); // вторая
  expect((screen.getAllByRole("radio")[1] as HTMLInputElement).checked).toBe(true);
  await user.tab(); // поле своего ответа первого вопроса
  await user.tab(); // первый чекбокс
  await user.keyboard(" ");
  expect((screen.getAllByRole("checkbox")[0] as HTMLInputElement).checked).toBe(true);
  await user.tab();
  await user.tab();
  await user.tab(); // своё к второму вопросу
  await user.keyboard("more{Enter}");
  expect(onAnswer).toHaveBeenCalledWith(7, [
    { Selected: [1], Text: "" },
    { Selected: [0], Text: "more" },
  ]);
});

test("declining calls Reject", async () => {
  const { onDecline, onAnswer } = setup([single]);
  await userEvent.click(screen.getByRole("button", { name: "Decline" }));
  expect(onDecline).toHaveBeenCalledWith(7);
  expect(onAnswer).not.toHaveBeenCalled();
});

test("a failed answer shows the reason and lets the user retry", async () => {
  const onAnswer = vi.fn().mockRejectedValueOnce(new Error("question 1 is not answered")).mockResolvedValue(undefined);
  render(<QuestionCard card={1} questions={[single]} onAnswer={onAnswer} onDecline={vi.fn()} />);
  await userEvent.click(screen.getAllByRole("radio")[0]);
  await userEvent.click(screen.getByRole("button", { name: "Answer" }));
  expect((await screen.findByRole("alert")).textContent).toContain("not answered");
  await userEvent.click(screen.getByRole("button", { name: "Answer" }));
  expect(onAnswer).toHaveBeenCalledTimes(2);
});

// Отвеченная карточка: вопрос и выбранный ответ, новых ответов не принимает.
test("an answered card shows the question and the answer and takes no input", () => {
  const given = parseGiven('{"answers":[{"question":"Which files?","selected":["a.go","c.go"],"text":"d.go"}]}')!;
  render(<AnsweredCard answers={given} declined={false} questions={["Which files?"]} />);
  const card = screen.getByLabelText("Answered question");
  expect(card.textContent).toContain("Which files?");
  expect(card.textContent).toContain("a.go; c.go; d.go");
  expect(card.querySelectorAll("input, textarea, button")).toHaveLength(0);
});

test("a declined result is not an answer", () => {
  expect(parseGiven("the user declined to answer")).toBeNull();
});

test("an own answer without text is not an answer", async () => {
  setup([single]);
  await userEvent.click(screen.getAllByRole("radio")[2]);
  expect((screen.getByRole("button", { name: "Answer" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.type(screen.getByRole("textbox"), "   ");
  expect((screen.getByRole("button", { name: "Answer" }) as HTMLButtonElement).disabled).toBe(true);
});
