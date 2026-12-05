import { useState } from "react"
import type { PlanQuestion } from "../../lib/plan"
import { submitOnModEnter } from "../design/commentHelpers"
import { Button } from "../ui/Button"
import { fieldClass } from "../document/fields"
import { chosenValues, questionOptions, toggledValues } from "./planParts"

type Respond = (body: { values?: string[]; text?: string }) => Promise<unknown>
type QuestionProps = { question: PlanQuestion; response?: { values_json: string; text: string }; disabled: boolean; onRespond: Respond }

function Required({ question }: { question: PlanQuestion }) {
  return question.required ? <span className="text-lw-needs"> (required)</span> : null
}

function FreeTextAnswer({ question, response, disabled, onRespond }: QuestionProps) {
  const [text, setText] = useState(response?.text ?? "")
  const blocked = disabled || !text.trim()
  const save = () => {
    if (!blocked) void onRespond({ text })
  }
  return <div>
    <label className="text-sm text-lw-text">{question.prompt}<Required question={question}/><textarea value={text} onChange={event => setText(event.target.value)} onKeyDown={event => submitOnModEnter(event, save)} className={`mt-2 ${fieldClass}`}/></label>
    <Button variant="secondary" size="sm" disabled={blocked} onClick={save} className="mt-2">Save answer</Button>
  </div>
}

function ChoiceAnswer({ question, response, disabled, onRespond }: QuestionProps) {
  const selected = chosenValues(response)
  return <fieldset><legend className="text-sm text-lw-text">{question.prompt}<Required question={question}/></legend><div className="mt-2 space-y-1">
    {questionOptions(question).map(option => <label key={option.id} className="flex min-h-6 gap-2 text-sm text-lw-text">
      <input className="mt-0.5 accent-lw-accent" type={question.kind === "single_choice" ? "radio" : "checkbox"} name={question.id} checked={selected.includes(option.id)} disabled={disabled} onChange={() => void onRespond({ values: toggledValues(question, selected, option.id) })}/>
      <span>{option.label}{option.description && <small className="block text-xs text-lw-text-2">{option.description}</small>}</span>
    </label>)}
  </div></fieldset>
}

// PlanQuestionControl is one of the agent's questions: a written answer, or
// one or several of its options.
export function PlanQuestionControl(props: QuestionProps) {
  return props.question.kind === "free_text" ? <FreeTextAnswer {...props}/> : <ChoiceAnswer {...props}/>
}
