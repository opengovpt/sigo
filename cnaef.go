package sigo

import (
	"slices"
	"strings"
)

// AreaName returns the name of a CNAEF education and training area, the
// three-digit code SIGO asks for when an action is created. The list is the
// annex to Portaria 256/2005, spelled as published.
func AreaName(code string) (string, bool) {
	name, ok := areas[code]
	return name, ok
}

// Areas returns the CNAEF areas, ordered by code.
func Areas() []Code {
	out := make([]Code, 0, len(areas))
	for c, n := range areas {
		out = append(out, Code{c, n})
	}
	slices.SortFunc(out, func(a, b Code) int { return strings.Compare(a.Code, b.Code) })
	return out
}

const nc = " — programas não classificados noutra área de formação"

var areas = map[string]string{
	"010": "Programas de base",
	"080": "Alfabetização",
	"090": "Desenvolvimento pessoal",
	"140": "Formação de professores/formadores e ciências da educação",
	"142": "Ciências da educação",
	"143": "Formação de educadores de infância",
	"144": "Formação de professores do ensino básico (1.º e 2.º ciclos)",
	"145": "Formação de professores de áreas disciplinares específicas",
	"146": "Formação de professores e formadores de áreas tecnológicas",
	"149": "Formação de professores/formadores e ciências da educação" + nc,
	"210": "Artes",
	"211": "Belas-artes",
	"212": "Artes do espectáculo",
	"213": "Áudio-visuais e produção dos media",
	"214": "Design",
	"215": "Artesanato",
	"219": "Artes" + nc,
	"220": "Humanidades",
	"221": "Religião e teologia",
	"222": "Línguas e literaturas estrangeiras",
	"223": "Língua e literatura materna",
	"225": "História e arqueologia",
	"226": "Filosofia e ética",
	"229": "Humanidades" + nc,
	"310": "Ciências sociais e do comportamento",
	"311": "Psicologia",
	"312": "Sociologia e outros estudos",
	"313": "Ciência política e cidadania",
	"314": "Economia",
	"319": "Ciências sociais e do comportamento" + nc,
	"320": "Informação e jornalismo",
	"321": "Jornalismo e reportagem",
	"322": "Biblioteconomia, arquivo e documentação",
	"329": "Informação e jornalismo" + nc,
	"340": "Ciências empresariais",
	"341": "Comércio",
	"342": "Marketing e publicidade",
	"343": "Finanças, banca e seguros",
	"344": "Contabilidade e fiscalidade",
	"345": "Gestão e administração",
	"346": "Secretariado e trabalho administrativo",
	"347": "Enquadramento na organização/empresa",
	"349": "Ciências empresariais" + nc,
	"380": "Direito",
	"420": "Ciências da vida",
	"421": "Biologia e bioquímica",
	"422": "Ciências do ambiente",
	"429": "Ciências da vida" + nc,
	"440": "Ciências físicas",
	"441": "Física",
	"442": "Química",
	"443": "Ciências da terra",
	"449": "Ciências físicas" + nc,
	"460": "Matemática e estatística",
	"461": "Matemática",
	"462": "Estatística",
	"469": "Matemática e estatística" + nc,
	"480": "Informática",
	"481": "Ciências informáticas",
	"482": "Informática na óptica do utilizador",
	"489": "Informática" + nc,
	"520": "Engenharia e técnicas afins",
	"521": "Metalurgia e metalomecânica",
	"522": "Electricidade e energia",
	"523": "Electrónica e automação",
	"524": "Tecnologia dos processos químicos",
	"525": "Construção e reparação de veículos a motor",
	"529": "Engenharia e técnicas afins" + nc,
	"540": "Indústrias transformadoras",
	"541": "Indústrias alimentares",
	"542": "Indústrias do têxtil, vestuário, calçado e couro",
	"543": "Materiais (indústrias da madeira, cortiça, papel, plástico, vidro e outros)",
	"544": "Indústrias extractivas",
	"549": "Indústrias transformadoras" + nc,
	"580": "Arquitectura e construção",
	"581": "Arquitectura e urbanismo",
	"582": "Construção civil e engenharia civil",
	"589": "Arquitectura e construção" + nc,
	"620": "Agricultura, silvicultura e pescas",
	"621": "Produção agrícola e animal",
	"622": "Floricultura e jardinagem",
	"623": "Silvicultura e caça",
	"624": "Pescas",
	"629": "Agricultura, silvicultura e pescas" + nc,
	"640": "Ciências veterinárias",
	"720": "Saúde",
	"721": "Medicina",
	"723": "Enfermagem",
	"724": "Ciências dentárias",
	"725": "Tecnologias de diagnóstico e terapêutica",
	"726": "Terapia e reabilitação",
	"727": "Ciências farmacêuticas",
	"729": "Saúde" + nc,
	"760": "Serviços sociais",
	"761": "Serviços de apoio a crianças e jovens",
	"762": "Trabalho social e orientação",
	"769": "Serviços sociais" + nc,
	"810": "Serviços pessoais",
	"811": "Hotelaria e restauração",
	"812": "Turismo e lazer",
	"813": "Desporto",
	"814": "Serviços domésticos",
	"815": "Cuidados de beleza",
	"819": "Serviços pessoais" + nc,
	"840": "Serviços de transporte",
	"850": "Protecção do ambiente",
	"851": "Tecnologia de protecção do ambiente",
	"852": "Ambientes naturais e vida selvagem",
	"853": "Serviços de saúde pública",
	"859": "Protecção do ambiente" + nc,
	"860": "Serviços de segurança",
	"861": "Protecção de pessoas e bens",
	"862": "Segurança e higiene no trabalho",
	"863": "Segurança militar",
	"869": "Serviços de segurança" + nc,
	"999": "Desconhecido ou não especificado",
}
