//
//  cmd_symsort.go
//  ropa
//
//  Created by p2k on 23.03.2025
//  Copyright (c) Patrick "p2k" Schneider
//
//  Licensed under the EUPL, Version 1.2 or – as soon they will be approved by
//  the European Commission - subsequent versions of the EUPL (the "Licence");
//  You may not use this work except in compliance with the Licence.
//  You may obtain a copy of the Licence at:
//
//  https://joinup.ec.europa.eu/collection/eupl/eupl-text-eupl-12
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the Licence is distributed on an "AS IS" basis,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the Licence for the specific language governing permissions and
//  limitations under the Licence.
//

package main

import (
	"fmt"
	"github.com/p2k/ropa/v2/grf"
)

func runSymsort(path string) bool {
	s, err := grf.OpenSymlinks(path)
	if err != nil {
		fmt.Println("Error while opening symlink file:", err)
		return false
	}

	err = s.WriteSorted()
	if err != nil {
		fmt.Println("Error while writing sorted symlink file:", err)
		return false
	}

	return true
}
