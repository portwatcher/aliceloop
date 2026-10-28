package main

import (
	"github.com/portwatcher/aliceloop/pkg/launch"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/runrecipe"
)

func library() recipe.Library { return runrecipe.Library() }

func games() launch.Games { return runrecipe.Games() }
