import { useState } from "react"
import type { PlanQuestion } from "../../lib/plan"
import { submitOnModEnter } from "../design/commentHelpers"
import { chosenValues, questionOptions, toggledValues } from "./planParts"

type Respond = (body: { values?: string[]; text?: string }) => Promise<unknown>
type QuestionProps = { question: PlanQuestion; response?: { values_json: string; text: string }; disabled: boolean; onRespond: Respond }

function Required({ question }: { question: PlanQuestion }) {
  return question.required ? <span className="text-amber-400"> *</span> : null
}

function FreeTextAnswer({ question, response, disabled, onRespond }: QuestionProps) {
  const [text, setText] = useState(response?.text ?? "")
  const blocked = disabled || !text.trim()
  const save = () => {
    if (!blocked) void onRespond({ text })
  }
  return <div>
    <label className="text-sm text-zinc-200">{question.prompt}<Required question={question}/><textarea value={text} onChange={event => setText(event.target.value)} onKeyDown={event => submitOnModEnter(event, save)} className="mt-2 w-full rounded border border-zinc-700 bg-zinc-900 p-2 text-sm"/></label>
    <button disabled={blocked} onClick={save} className="mt-1 text-xs text-indigo-300">Save answer</button>
  </div>
}

function ChoiceAnswer({ question, response, disabled, onRespond }: QuestionProps) {
  const selected = chosenValues(response)
  return <fieldset><legend className="text-sm">{question.prompt}<Required question={question}/></legend><div className="mt-2 space-y-1">
    {questionOptions(question).map(option => <label key={option.id} className="flex gap-2 text-sm text-zinc-400">
      <input type={question.kind === "single_choice" ? "radio" : "checkbox"} name={question.id} checked={selected.includes(option.id)} disabled={disabled} onChange={() => void onRespond({ values: toggledValues(question, selected, option.id) })}/>
      <span>{option.label}{option.description && <small className="block text-zinc-600">{option.description}</small>}</span>
    </label>)}
  </div></fieldset>
}

// PlanQuestionControl is one of the agent's questions: a written answer, or
// one or several of its options.
export function PlanQuestionControl(props: QuestionProps) {
  return props.question.kind === "free_text" ? <FreeTextAnswer {...props}/> : <ChoiceAnswer {...props}/>
}
