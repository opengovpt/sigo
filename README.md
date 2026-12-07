# sigo

A Go library for the data a training entity records in **SIGO**, the
Portuguese state system for training actions, trainees and training
certificates. It has no dependencies beyond the standard library.

SIGO (*Sistema de Informação e Gestão da Oferta Educativa e Formativa*,
[sigo.pt](https://www.sigo.pt), contact sigo@agse.pt) is where training
entities register actions outside the national qualifications catalogue,
enrol trainees and issue the *Certificado de Formação Profissional*.
SIGO has **no public API**. Its website is a sign-in page, with a username
and password or with Chave Móvel Digital. Vendors work around this
either by exporting a file for an import screen inside SIGO or by
driving the website with a robot.

## What it does today

The library never contacts SIGO. It gives you:

- **The domain as Go types.** `Entity`, `Action` (CNAEF area, dates,
  regime, `Module`s, `Enrolment`s), `Trainee`, `Result` and
  `Certificate`.
- **Validation that reports every problem at once.**
  `Action.Validate` returns `Problems`, each with a field path such as
  `Enrolments[0].Trainee.NIF`. It checks:
  - NIF and NIPC check digits, and the Cartão de Cidadão document-number
    check digit;
  - postal codes in the form 0000-000;
  - full names without initials;
  - the CNAEF area code (Portaria 256/2005);
  - that the dates are in order;
  - that each identity document is still valid on the action's last day.
  The single checks are exported as well: `ValidNIF`, `ValidCC`,
  `ValidPostalCode` and `ValidFullName`.
- **An entry sheet per action.** `EntrySheet` lists, screen by screen and
  in SIGO's order, what a person types into SIGO to:
  1. register the action;
  2. search for, record, enrol and plan each trainee;
  3. once results exist, certify each trainee.

  `WriteCSV` and `WriteText` render the sheet. It refuses an action that
  does not validate, so that only checked values reach SIGO.
- **The certificate's fields.** `NewCertificate` fills the fields of the
  model in the annex to Portaria 474/2010, numbered
  `nº sequencial/ano` with the entity's acronym. It refuses an enrolment
  without a pass, because the model certifies completion
  *com aproveitamento* only.

```go
sheet, err := sigo.EntrySheet(action)
if err != nil {
	for _, p := range err.(sigo.Problems) {
		fmt.Println(p.Field, p.Message)
	}
	return
}
sigo.WriteText(os.Stdout, sheet)
```

## What it does not do

- It does not sign in to SIGO, send data to it, or read data back.
- It does not draw the certificate. SIGO issues it, and the entity
  authenticates it with a stamp or white seal and its legal
  representative's signature (Portaria 474/2010, art. 2.º and 3.º).
- It does not know SIGO's own code lists, apart from CNAEF. These are
  the lists for schooling, *condição perante o trabalho*, *regime de
  funcionamento*, nationality and municipalities. Those fields are free
  text: type them as SIGO's list names them.
- The screen order comes from published walkthroughs of the "Outra
  Formação Profissional" flow, not from SIGO's documentation. SIGO may
  ask for fields the sheet does not list yet.

## Roadmap

1. **Import file.** Training courses on SIGO mention importing trainees,
   modules and actions, but the file format is not published. Once the
   operator documents it, add an exporter for that file next to
   `EntrySheet`.
2. **Browser driver, as a last resort.** It would sign in with the
   entity's own SIGO username and password and fill the same screens the
   entry sheet lists. Sign-in with Chave Móvel Digital needs the holder's
   phone and PIN and cannot be automated.

Every user must use their own entity's SIGO credentials. This library
never asks for anyone else's, and no future part of it will.

## Legal basis

- [Decreto-Lei n.º 396/2007](https://diariodarepublica.pt/dr/detalhe/decreto-lei/396-2007-628017),
  art. 7.º: a completed certified training action outside the national
  qualifications catalogue is proven by a *certificado de formação
  profissional* (n.º 6 in the wording that Portaria 474/2010 cites; the
  decree was republished by Decreto-Lei n.º 14/2017).
- [Portaria n.º 474/2010](https://diariodarepublica.pt/dr/detalhe/portaria/474-2010-334589):
  - art. 3.º and its annex set the certificate model and state that SIGO
    issues it;
  - art. 4.º requires entities to keep certificate information in SIGO
    up to date.
- [Portaria n.º 256/2005](https://diariodarepublica.pt/dr/detalhe/portaria/256-2005-572672):
  the CNAEF education and training areas.

## Resumo em português

Biblioteca Go, de código aberto, para os dados que uma entidade formadora
regista no SIGO, que não tem API pública. A biblioteca:

- valida a ação, os formandos e os documentos (NIF, NIPC, Cartão de
  Cidadão, código postal, nome completo, datas, validade do documento) e
  devolve todos os problemas de uma vez;
- produz, por ação, uma folha com o que se escreve em cada ecrã do SIGO,
  em CSV ou texto;
- preenche os campos do certificado da Portaria n.º 474/2010, que só é
  emitido com aproveitamento.

Não comunica com o SIGO. Cada utilizador usa as credenciais da sua própria
entidade.

## Licence

Apache License 2.0. See [LICENSE](LICENSE).
