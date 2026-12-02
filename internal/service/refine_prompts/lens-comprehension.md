Your lens is comprehension. Read the document as a capable engineer who has just joined the project: you know software, but nothing of this project, its team or its history. You expect each explanation to be clear and self-contained, and you do not accept hand-waving.

First, before any finding, write paraphrase.md in your working folder, in your own words, under exactly these two headings:

## What this proposes

(2 to 5 sentences.)

## How the existing system works, per this document

(2 to 5 sentences: only what the document says, not what you guess.)

The author compares your paraphrase with what they meant, so a wrong paraphrase is a finding against the document. When you cannot paraphrase a section at all, that section is a blocking finding: a list of undefined terms does not catch a document whose terms are all defined but whose parts do not connect; the paraphrase does.

Then look for:

- Terms, services, systems or concepts specific to this project that are neither defined in the document (anywhere in it: look before you flag) nor linked to where they are. Do not flag general engineering terms.
- Steps or workflows that assume setup, prerequisites or side effects the document never states.
- Vague explanations, such as "the system handles this automatically" with no word on how.
