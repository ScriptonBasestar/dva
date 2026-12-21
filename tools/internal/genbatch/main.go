package main

import (
	"fmt"
	"os"

	"github.com/ScriptonBasestar/dva/tools/internal/agentdenygen"
	"github.com/ScriptonBasestar/dva/tools/internal/flowgen"
	"github.com/ScriptonBasestar/dva/tools/internal/skillgen"
)

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func main() {
	fmt.Println("Rendering self-contained Agent Mesh DVA flows...")
	must(flowgen.Generate())
	fmt.Println("Generating platform skill artifacts from skills/...")
	must(skillgen.Generate("."))
	fmt.Println("Rendering agent-runtime deny-rule coverage doc from internal/agentdeny...")
	must(agentdenygen.Generate("."))
}
