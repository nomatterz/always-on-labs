# Open items

What we are not sure about, and what we would try next. What is decided is in the [ADRs](docs/adr/README.md).

1. [How severe is a problem?](#1-how-severe-is-a-problem)
2. [Where else can problems come from?](#2-where-else-can-problems-come-from)
3. [What should the memory keep?](#3-what-should-the-memory-keep)
4. [Where do we need Agent Substrate?](#4-where-do-we-need-agent-substrate)
5. [What is Temporal worth here?](#5-what-is-temporal-worth-here)
6. [What else can agentgateway do for us?](#6-what-else-can-agentgateway-do-for-us)
7. [How should we talk to the agent?](#7-how-should-we-talk-to-the-agent)
8. [How do we know that a change helps?](#8-how-do-we-know-that-a-change-helps)

## 1. How severe is a problem?

**Today:** a decision model answers four yes/no questions, and rules make a severity of them. High is investigated at once, the rest when a person clicks ([ADR 6](docs/adr/0006-two-stage-model-pipeline.md)).

**What bothers us**

- **The answer changes.** The same pod was "high" and then "medium" a few minutes later, because the model was not sure whether it affects others.
- **A wrong "low" is easy to miss.** Nobody looks at it, and its facts are gone after 12 hours.
- **Medium waits for a person.** If nobody opens the page, nothing happens.
- **Critical namespaces are a list** that somebody has to keep up to date.

**Ideas**

| Idea | Why |
|---|---|
| Measure the harm instead of asking for it: how many calls to the service fail now? | The service map already has these numbers |
| Raise the severity if a problem lasts or comes back | Time and the memory tell more than one warning |
| Keep a severity for some minutes before it can go down | It stops the changes |
| Let a person say "this was wrong", and collect these cases | We get real examples to test with |

## 2. Where else can problems come from?

**Today:** only Warning events of Kubernetes. A service that runs but answers with errors is not noticed.

| Source | What it would add | What is hard |
|---|---|---|
| Failure rates of the service map | Problems without any warning. We already measure them | What is normal for each service? |
| Alerts of the monitoring | Rules that people already trust | The same problem comes twice, as an alert and as a warning |
| Failed CI runs and deployments | The change that caused the problem | It has nothing to do with a pod or a namespace |
| Logs | Errors inside of an application | Far too many for a model |

A new source needs four things: what it is about, what happened, when, and **how we know that it is over**. Kubernetes answers the last one if we ask, but most others do not. Our code uses cluster, namespace, kind and name everywhere, so a more general name for a thing comes first.

## 3. What should the memory keep?

**Today:** facts of each problem. After 12 hours, reflection turns them into a pattern or drops them ([ADR 20](docs/adr/0020-memory-in-x-ray.md)).

**Which model for reflection?** With `gemini-3.5-flash-lite`, one pass dropped the facts of 20 old problems and saved no new pattern. `gemini-4-hydrogen` had found that three services failed right after a wrong image. But it has 20 free calls a day instead of 500, so we use the first one. Reflection runs rarely, so a better model may be worth its price.

**Stronger rules for deleting.** Now code only checks the age. Dropped facts are gone for good. We think about:

- at most a few in one pass, so that one bad pass cannot do much harm;
- only facts that are in a pattern, or that a person released;
- a week in a "trash" before they are really gone.

**A better order.** Now there is one entry for each problem. Perhaps these help an investigation more:

| By | It would answer |
|---|---|
| Service, as a timeline | "What happened to checkout this month?" |
| Kind of failure, across services | "Who else ran out of memory after an update?" |
| **What was changed right before it was over** | "What helped the last time?" This is a fact, not an opinion of a model, and we do not save it yet |

**Also open:** when is a pattern too old? Should a person confirm a pattern or a cause, so that we can trust it more?

## 4. Where do we need Agent Substrate?

**Today:** the watcher is a normal pod, and each investigation and reflection gets a sandbox ([ADR 11](docs/adr/0011-lab-4-in-cluster-and-ax.md)).

| Where | Do we need it? |
|---|---|
| The watcher | **No.** It must see every event, so it can never sleep |
| An investigation | **For safety, yes.** The model reads logs that anyone can write to, so it should have no keys and start clean each time. **For saving resources, hardly:** it only takes some seconds |
| Reflection | **Not really.** It reads only our own memory. We use it to have one way for both |
| The chat | **For safety, yes**, and it sleeps most of the time |
| Later: an agent that runs commands or repairs something | **Yes.** This is where a sandbox matters most |
| Later: an agent that waits hours for a person | **Yes.** Then sleeping saves something |

**What it costs:** two more systems, AX and Agent Substrate, with a database, certificates that expire when the Mac sleeps, and an API that still changes.

**The question:** for short jobs like ours, would a Kubernetes Job with gVisor be enough? We would lose suspend and resume, and would have to add the keys in another way.

## 5. What is Temporal worth here?

**Today:** investigations, reflections and schedules are workflows ([ADR 12](docs/adr/0012-lab-5-temporal-workflows.md)).

**Our honest view:** these workflows are simple. An investigation has about 10 steps and takes 5 to 30 seconds, so starting it again would not hurt much. Temporal helped most when the model was overloaded, and with schedules, which have to survive a restart.

It would be worth more for work that is long, has several parts, or waits for somebody:

| Workflow | Why it needs Temporal |
|---|---|
| **One workflow for each incident:** find the cause, suggest a fix, wait until a person applied it, check that it helped | It takes hours, and must not forget where it is |
| **Several investigations of one incident:** one for each affected service, then one answer | Parts run at the same time and can fail alone |
| **Ask before a repair:** open a pull request, wait for the approval, watch the rollout, undo it if it got worse | It waits for people, and must undo steps in the right order |
| **Investigate step by step:** look at the cheap sources first, and only go on if the cause is not clear | It saves model calls, and shows a first hypothesis early |

We would start with the first one, as it also answers "what helped the last time?" for the memory.

## 6. What else can agentgateway do for us?

**Today:** the agent reaches everything through a gateway of its own ([platform](platform/README.md#gateways)). We only use it to route the calls, to log them, and to keep others out.

The version that we run can do more. We have not tried any of this yet:

| What it can do | What it would solve |
|---|---|
| **Limit requests and tokens** | Sandboxes do not share our limit of model calls per minute, so several at once can exceed it. One limit at the gateway would hold for all |
| **Rules for each MCP tool:** who may call which one | Our code decides now which tools an agent gets. A rule outside of the agent holds even if the agent is taken over |
| **Check what goes to a model and comes back**, also for MCP | Logs can contain passwords, or text that tries to give the agent orders |
| **Another model if the first one fails** | Our model is overloaded from time to time (error 503), and then an investigation has to wait |
| **One address for several MCP servers** | The agent would know one address instead of four |
| **Logins with a key or a token** | Temporal and the Kubernetes MCP server have no login. Only network rules protect them |

**What we have to find out**

- The decision model uses an API of Google that a gateway for language models may not know.
- Which limits belong in the gateway, and which in the agent? The agent knows why it calls a model, and the gateway sees all calls.
- The gateway of AX also checks addresses and adds keys. Do we need both?

We would start with the limit, as it solves a problem that we have.

## 7. How should we talk to the agent?

**Today:** one can speak with the agent on its page. A voice model holds the conversation and answers from what the agent already knows, after about 2 seconds. Only harder questions go to the chat agent, which takes 5 to 13 seconds ([ADR 18](docs/adr/0018-voice.md)).

**What bothers us**

- **It does not work with sandboxes.** The gateway of the sandbox refuses the connection that voice needs, if it has to add the key. So there is voice only while everything runs in one pod.
- **It depends on one provider.** The rest of the agent can use other models, but voice needs Gemini Live, and Chrome.
- **Our limits do not fit.** A whole conversation counts as one request, and the microphone costs money also in silence.
- **We hardly test it.** It was broken for some hours after we moved all calls to our gateway, and nobody noticed. A question read out by a computer would be a good automatic test.

**Ways to build it**

| Way | Good | Bad |
|---|---|---|
| **Wait** for an AX with a newer Substrate, which allows such connections | Nothing to build, and voice moves into a sandbox | We do not know when it comes |
| **Keep the voice in the always-on pod**, and only send its questions to the sandbox | Works now | This pod needs the key of the voice model, and hears everything |
| **Three steps:** speech to text, our own ReAct agent, text to speech | Any provider, the same agent and memory as in the chat, and it can run in a sandbox | Slower. Is it still a conversation? |

**What is it good for?** Perhaps less for asking, and more for being told: at night, the agent calls the person on duty, says in two sentences what is broken, and answers questions. That would also solve that nobody is told while the page is closed.

## 8. How do we know that a change helps?

We have single examples, not measurements. So the first step for all of the above is **a fixed set of failures** that a script can cause and undo, each with its known cause: a wrong image, too little memory, a dependency that is down, a failing probe, and some harmless ones.

Then we can compare with numbers: right causes, right severities, model calls and tokens.

## Smaller things

- **Nobody is told** about a problem while the page is closed.
- **The page has no login**, and what the agent reads goes to the model provider.
- **After an update of the agent**, a running workflow starts again.
- **Not tested yet:** the installation on an empty cluster from start to finish, several clusters at once, and another model provider than Gemini.
- **Limits in the code** are marked with `shortcut:` and say when to change them: `grep -rn 'shortcut:' agent`.
