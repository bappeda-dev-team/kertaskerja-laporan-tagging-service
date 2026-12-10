package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

var db *sql.DB

func initDB() {
	dsn := os.Getenv("PERENCANAAN_DB_URL")
	if dsn == "" {
		log.Fatal("PERENCANAAN_DB_URL env tidak terdefinisi")
	}

	var err error
	db, err = sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("[FATAL] Error connecting to db: %v", err)
	}

	log.Printf("koneksi ke database berhasil")
	db.SetMaxOpenConns(70)
	db.SetMaxIdleConns(300)
	db.SetConnMaxIdleTime(5 * time.Minute)
	db.SetConnMaxLifetime(60 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	err = db.PingContext(ctx)
	if err != nil {
		log.Printf("Gagal terhubung ke database dalam 10 detik: %v", err)
		log.Printf("Mencoba koneksi ulang...")

		// Coba lagi dengan timeout yang lebih lama
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		err = db.PingContext(ctx)
		if err != nil {
			db.Close()
			log.Fatalf("Koneksi database gagal setelah percobaan ulang: %v", err)
		}
	}

	log.Print("Berhasil terhubung ke database")
	log.Printf("Max Open Connections: %d", db.Stats().MaxOpenConnections)
	log.Printf("Open Connections: %d", db.Stats().OpenConnections)
	log.Printf("In Use Connections: %d", db.Stats().InUse)
	log.Printf("Idle Connections: %d", db.Stats().Idle)
}

// parent = strategic
// child = tactical
func getBidangUrusanByPokinIdParent(idPokinParent int) (BidangUrusan, error) {
	rows, err := db.Query(`
	select bidur.kode_bidang_urusan, bidur.nama_bidang_urusan
	from tb_rencana_kinerja rekin
	LEFT JOIN tb_subkegiatan_terpilih sub_rekin ON sub_rekin.rekin_id = rekin.id
	LEFT JOIN tb_bidang_urusan bidur ON bidur.kode_bidang_urusan = SUBSTRING(sub_rekin.kode_subkegiatan, 1, 4)
	where rekin.id_pohon in (
		select pokin.id from tb_pohon_kinerja pokin
		where pokin.parent in (
			select id
			from tb_pohon_kinerja
			where parent = ? and jenis_pohon in ('Tactical', 'Tactical Pemda')
		) and jenis_pohon in ('Operational', 'Operational Pemda')
	) LIMIT 1;`, idPokinParent)

	if err != nil {
		return BidangUrusan{}, fmt.Errorf("query error: %w", err)
	}
	defer rows.Close()

	var bidUr BidangUrusan
	for rows.Next() {
		if err := rows.Scan(&bidUr.KodeBidangUrusan, &bidUr.NamaBidangUrusan); err != nil {
			if err == sql.ErrNoRows {
				return BidangUrusan{}, fmt.Errorf("bidang urusan tidak ditemukan")
			}
			return BidangUrusan{}, fmt.Errorf("query error: %w", err)
		}
	}
	return bidUr, nil
}

// parent = tactical
// child = operational
func getProgramByPokinIdParent(idPokinParent int) (Program, error) {
	rows, err := db.Query(`
	select prg.kode_program, prg.nama_program
	from tb_rencana_kinerja rekin
	LEFT JOIN tb_subkegiatan_terpilih sub_rekin ON sub_rekin.rekin_id = rekin.id
	LEFT JOIN tb_master_program prg
			ON prg.kode_program = SUBSTRING(sub_rekin.kode_subkegiatan, 1, 7)
	where rekin.id_pohon in (
		select pokin.id from tb_pohon_kinerja pokin
		where pokin.parent = ? and jenis_pohon in ('Operational', 'Operational Pemda')
	) LIMIT 1;`, idPokinParent)

	if err != nil {
		return Program{}, fmt.Errorf("query error: %w", err)
	}
	defer rows.Close()

	var prg Program
	for rows.Next() {
		if err := rows.Scan(&prg.KodeProgram, &prg.NamaProgram); err != nil {
			if err == sql.ErrNoRows {
				return Program{}, fmt.Errorf("bidang urusan tidak ditemukan")
			}
			return Program{}, fmt.Errorf("query error: %w", err)
		}
	}
	return prg, nil
}

func getIndikatorProgram(kodeProgram string, kodeOpd string, tahun int) ([]IndikatorProgram, error) {
	rows, err := db.Query(`
			SELECT im.indikator
			FROM tb_indikator_matrix im
			WHERE im.kode = ?
			AND im.kode_opd = ?
			AND im.tahun  = ?
			AND im.jenis  = 'penetapan'
			ORDER BY im.kode_indikator
	`, kodeProgram, kodeOpd, tahun)
	if err != nil {
		return nil, fmt.Errorf("query error: %w", err)
	}

	defer rows.Close()

	indikators := make([]IndikatorProgram, 0)
	var indPrg IndikatorProgram
	for rows.Next() {
		if err := rows.Scan(&indPrg.Indikator); err != nil {
			if err == sql.ErrNoRows {
				return nil, nil
			}
			return nil, fmt.Errorf("query error: %w", err)
		}

		indikators = append(indikators, indPrg)
	}

	return indikators, nil
}

func getPelaksanaanRenaksi(idRekin string) (WaktuPelaksanaan, error) {
	query := `
		SELECT renaksi.bulan, renaksi.bobot
		FROM tb_pelaksanaan_rencana_aksi renaksi
		JOIN tb_rencana_aksi ON tb_rencana_aksi.id = renaksi.rencana_aksi_id
		JOIN tb_rencana_kinerja rekin ON tb_rencana_aksi.rencana_kinerja_id = rekin.id
		WHERE rekin.id = ?`

	rows, err := db.Query(query, idRekin)
	if err != nil {
		return WaktuPelaksanaan{}, fmt.Errorf("query error: %w", err)
	}
	defer rows.Close()

	var result WaktuPelaksanaan

	for rows.Next() {
		var bulan, bobot int
		if err := rows.Scan(&bulan, &bobot); err != nil {
			log.Printf("[ERROR] scan renaksi error: %v", err)
			return WaktuPelaksanaan{}, fmt.Errorf("scan error: %w", err)
		}

		switch {
		case bulan >= 1 && bulan <= 3:
			result.Tw1 += bobot
		case bulan >= 4 && bulan <= 6:
			result.Tw2 += bobot
		case bulan >= 7 && bulan <= 9:
			result.Tw3 += bobot
		case bulan >= 10 && bulan <= 12:
			result.Tw4 += bobot
		}
	}

	if err := rows.Err(); err != nil {
		return WaktuPelaksanaan{}, fmt.Errorf("rows error: %w", err)
	}

	return result, nil
}

func getPaguByPokinIds(idPokins []int) (map[string]Pagu, error) {
	if len(idPokins) == 0 {
		return map[string]Pagu{}, nil
	}

	placeholders := make([]string, len(idPokins))
	args := make([]any, len(idPokins))

	for i, id := range idPokins {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf(`
		SELECT
			rekin.id,
			SUM(rinbel.anggaran) AS total_pagu
		FROM tb_rencana_kinerja rekin
		JOIN tb_pohon_kinerja pokin ON rekin.id_pohon = pokin.id
		JOIN tb_rencana_aksi renaksi ON renaksi.rencana_kinerja_id = rekin.id
		JOIN tb_rincian_belanja rinbel ON rinbel.renaksi_id = renaksi.id
		WHERE pokin.id IN (%s)
		GROUP BY rekin.id
	`, strings.Join(placeholders, ","))

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string]Pagu)

	for rows.Next() {
		var id string
		var total sql.NullInt64

		if err := rows.Scan(&id, &total); err != nil {
			return nil, err
		}

		if total.Valid {
			result[id] = Pagu(total.Int64)
		}
	}

	return result, nil
}

func getPaguByPokin(idPokin int) (map[string]Pagu, error) {
	query := `
		SELECT
			rekin.id,
			SUM(rinbel.anggaran) AS total_pagu
		FROM tb_rencana_kinerja rekin
		JOIN tb_pohon_kinerja pokin ON rekin.id_pohon = pokin.id
		JOIN tb_rencana_aksi renaksi ON renaksi.rencana_kinerja_id = rekin.id
		JOIN tb_rincian_belanja rinbel ON rinbel.renaksi_id = renaksi.id
		WHERE pokin.id = ?
		GROUP BY rekin.id
	`

	rows, err := db.Query(query, idPokin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string]Pagu)

	for rows.Next() {
		var id string
		var total sql.NullInt64
		if err := rows.Scan(&id, &total); err != nil {
			return nil, err
		}
		if total.Valid {
			result[id] = Pagu(total.Int64)
		}
	}

	return result, nil
}

type IdPokinsJenisPohon struct {
	idPokin    int
	jenisPohon string
}

func getRencanaKinerjaByIdPokins(req []IdPokinsJenisPohon, tahun int) (map[int][]PelaksanaPokin, error) {
	result := make(map[int][]PelaksanaPokin)

	if len(req) == 0 {
		return result, nil
	}

	// map pokin → jenis
	jenisMap := make(map[int]string)
	var idPokins []int

	for _, r := range req {
		idPokins = append(idPokins, r.idPokin)
		jenisMap[r.idPokin] = r.jenisPohon
	}

	// pagu batch
	paguMap, err := getPaguByPokinIds(idPokins)
	if err != nil {
		return nil, err
	}

	// placeholder query
	placeholders := make([]string, len(idPokins))
	args := make([]any, len(idPokins))

	for i, id := range idPokins {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf(`
	SELECT DISTINCT
	       pokin.id,
	       rekin.id,
	       rekin.nama_rencana_kinerja,
	       pegawai.nama,
	       pegawai.nip,
	       subkegiatan.kode_subkegiatan,
	       subkegiatan.nama_subkegiatan,
	       prog.kode_program,
               prog.nama_program,
	       rekin.catatan,
               rekin.kode_opd
	FROM tb_rencana_kinerja rekin
	JOIN tb_pegawai pegawai ON pegawai.nip = rekin.pegawai_id
	JOIN tb_pohon_kinerja pokin ON rekin.id_pohon = pokin.id
	LEFT JOIN tb_subkegiatan_terpilih sub_rekin ON sub_rekin.rekin_id = rekin.id
	LEFT JOIN tb_subkegiatan subkegiatan ON subkegiatan.kode_subkegiatan = sub_rekin.kode_subkegiatan
        LEFT JOIN tb_master_program prog ON prog.kode_program = SUBSTRING_INDEX(sub_rekin.kode_subkegiatan, '.', 3)
	WHERE rekin.kode_opd = pokin.kode_opd
	AND pokin.id IN (%s)
	`, strings.Join(placeholders, ","))

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// pokin → nip → pelaksana
	pelaksanaMap := make(map[int]map[string]*PelaksanaPokin)
	seen := make(map[int]map[string]map[string]Pagu)

	for rows.Next() {

		var pokinId int
		var rekin RencanaKinerjaAsn
		var kodeSub, namaSub,
			kodePrg, namaPrg sql.NullString
		var kodeOpd string

		if err := rows.Scan(
			&pokinId,
			&rekin.IdRekin,
			&rekin.RencanaKinerja,
			&rekin.NamaPelaksana,
			&rekin.NIPPelaksana,
			&kodeSub,
			&namaSub,
			&kodePrg,
			&namaPrg,
			&rekin.Catatan,
			&kodeOpd,
		); err != nil {
			return nil, err
		}

		if kodeSub.Valid {
			rekin.KodeSubkegiatan = kodeSub.String
		}
		if namaSub.Valid {
			rekin.NamaSubkegiatan = namaSub.String
		}

		if kodePrg.Valid {
			rekin.KodeProgram = kodePrg.String

			indPrograms, err := getIndikatorProgram(rekin.KodeProgram, kodeOpd, tahun)
			if err != nil {
				log.Printf("failed to get indikator program %s: %v", rekin.KodeProgram, err)
			} else {
				rekin.IndikatorPrograms = indPrograms
			}
		}

		if namaPrg.Valid {
			rekin.NamaProgram = namaPrg.String
		}

		if p, ok := paguMap[rekin.IdRekin]; ok {
			rekin.Pagu = p
		}

		// renaksi / tahapan
		pelaksanaanRenaksi, err := getPelaksanaanRenaksi(rekin.IdRekin)
		if err != nil {
			log.Printf("[ERROR] Get Renaksi error: %v", err)
			return nil, fmt.Errorf("getRPelaksanaanRenaksi: %w", err)
		}
		rekin.TahapanPelaksanaan = pelaksanaanRenaksi

		// init maps
		if _, ok := pelaksanaMap[pokinId]; !ok {
			pelaksanaMap[pokinId] = make(map[string]*PelaksanaPokin)
			seen[pokinId] = make(map[string]map[string]Pagu)
		}

		key := rekin.NIPPelaksana

		if _, ok := pelaksanaMap[pokinId][key]; !ok {
			pelaksanaMap[pokinId][key] = &PelaksanaPokin{
				NamaPelaksana: rekin.NamaPelaksana,
				NIPPelaksana:  rekin.NIPPelaksana,
			}
			seen[pokinId][key] = make(map[string]Pagu)
		}

		if existing, ok := seen[pokinId][key][rekin.IdRekin]; ok {

			// bug pagu
			seen[pokinId][key][rekin.IdRekin] = existing

			for i := range pelaksanaMap[pokinId][key].RencanaKinerjas {
				if pelaksanaMap[pokinId][key].RencanaKinerjas[i].IdRekin == rekin.IdRekin {
					pelaksanaMap[pokinId][key].RencanaKinerjas[i].Pagu =
						seen[pokinId][key][rekin.IdRekin]
				}
			}

		} else {

			seen[pokinId][key][rekin.IdRekin] = rekin.Pagu
			pelaksanaMap[pokinId][key].RencanaKinerjas =
				append(pelaksanaMap[pokinId][key].RencanaKinerjas, rekin)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	// convert map
	for pokinId, pelaksanas := range pelaksanaMap {

		for _, p := range pelaksanas {
			result[pokinId] = append(result[pokinId], *p)
		}
	}

	return result, nil
}

func getRencanaKinerjaPokin(idPokin int, jenisPohon string) ([]PelaksanaPokin, error) {
	paguMap, err := getPaguByPokin(idPokin)
	if err != nil {
		return nil, err
	}

	query := `
		SELECT DISTINCT rekin.id,
		       rekin.nama_rencana_kinerja,
		       pegawai.nama,
		       pegawai.nip,
		       subkegiatan.kode_subkegiatan,
		       subkegiatan.nama_subkegiatan,
               rekin.catatan
		FROM tb_rencana_kinerja rekin
		JOIN tb_pegawai pegawai ON pegawai.nip = rekin.pegawai_id
		JOIN tb_pohon_kinerja pokin ON rekin.id_pohon = pokin.id
		LEFT JOIN tb_subkegiatan_terpilih sub_rekin ON sub_rekin.rekin_id = rekin.id
		LEFT JOIN tb_subkegiatan subkegiatan ON subkegiatan.kode_subkegiatan = sub_rekin.kode_subkegiatan
		WHERE rekin.kode_opd = pokin.kode_opd AND pokin.id = ?`

	rows, err := db.Query(query, idPokin)
	if err != nil {
		return nil, fmt.Errorf("query error: %w", err)
	}
	defer rows.Close()

	pelaksanaRekins := make(map[string]*PelaksanaPokin)
	seen := make(map[string]map[string]Pagu) // key: nip -> id_rekin -> total pagu

	for rows.Next() {
		var rekin RencanaKinerjaAsn
		var kodeSub, namaSub sql.NullString

		if err := rows.Scan(
			&rekin.IdRekin,
			&rekin.RencanaKinerja,
			&rekin.NamaPelaksana,
			&rekin.NIPPelaksana,
			&kodeSub,
			&namaSub,
			&rekin.Catatan,
		); err != nil {
			log.Printf("[ERROR] scan rekin error: %v", err)
			return nil, fmt.Errorf("scan error: %w", err)
		}

		// Handle NULL dengan NullString/NullInt64
		if kodeSub.Valid {
			rekin.KodeSubkegiatan = kodeSub.String
		}
		if namaSub.Valid {
			rekin.NamaSubkegiatan = namaSub.String
		}

		if p, ok := paguMap[rekin.IdRekin]; ok {
			rekin.Pagu = p
		}

		rekin.KodeBidangUrusan = "-"
		rekin.NamaBidangUrusan = "-"
		if jenisPohon == "Strategic" || jenisPohon == "Strategic Pemda" {
			if bidangUrusan, err := getBidangUrusanByPokinIdParent(idPokin); err == nil {
				rekin.KodeBidangUrusan = bidangUrusan.KodeBidangUrusan
				rekin.NamaBidangUrusan = bidangUrusan.NamaBidangUrusan
			} else {
				log.Printf("[ERROR] Get Urusan error: %v", err)
			}
		}

		rekin.KodeProgram = "-"
		rekin.NamaProgram = "-"
		if jenisPohon == "Tactical" || jenisPohon == "Tactical Pemda" {
			if program, err := getProgramByPokinIdParent(idPokin); err == nil {
				rekin.KodeProgram = program.KodeProgram
				rekin.NamaProgram = program.NamaProgram
			} else {
				log.Printf("[ERROR] Get Program error: %v", err)
			}
		}

		// renaksi / tahapan
		pelaksanaanRenaksi, err := getPelaksanaanRenaksi(rekin.IdRekin)
		if err != nil {
			log.Printf("[ERROR] Get Renaksi error: %v", err)
			return nil, fmt.Errorf("getRPelaksanaanRenaksi: %w", err)
		}
		rekin.TahapanPelaksanaan = pelaksanaanRenaksi

		key := rekin.NIPPelaksana
		if _, ok := pelaksanaRekins[key]; !ok {
			pelaksanaRekins[key] = &PelaksanaPokin{
				NamaPelaksana:   rekin.NamaPelaksana,
				NIPPelaksana:    rekin.NIPPelaksana,
				RencanaKinerjas: []RencanaKinerjaAsn{},
			}
			seen[key] = make(map[string]Pagu)
		}

		if existingPagu, ok := seen[key][rekin.IdRekin]; ok {
			// bug pagu
			seen[key][rekin.IdRekin] = existingPagu
			for i := range pelaksanaRekins[key].RencanaKinerjas {
				if pelaksanaRekins[key].RencanaKinerjas[i].IdRekin == rekin.IdRekin {
					pelaksanaRekins[key].RencanaKinerjas[i].Pagu = seen[key][rekin.IdRekin]
					break
				}
			}
		} else {
			seen[key][rekin.IdRekin] = rekin.Pagu
			pelaksanaRekins[key].RencanaKinerjas = append(pelaksanaRekins[key].RencanaKinerjas, rekin)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows error: %w", err)
	}

	// convert map ke slice
	var pelaksanas []PelaksanaPokin
	for _, p := range pelaksanaRekins {
		pelaksanas = append(pelaksanas, *p)
	}

	return pelaksanas, nil
}

func getIndikatorPokinbyIdPokins(idPokins []int) (map[int][]IndikatorPohon, error) {
	result := make(map[int][]IndikatorPohon)

	if len(idPokins) == 0 {
		return result, nil
	}

	placeholders := make([]string, len(idPokins))
	args := make([]any, len(idPokins))

	for i, id := range idPokins {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf(`
	SELECT
		ind.id,
		ind.pokin_id,
		ind.indikator,
		tgt.id,
		tgt.target,
		tgt.satuan,
		tgt.tahun
	FROM tb_indikator ind
	LEFT JOIN tb_target tgt ON tgt.indikator_id = ind.id
	WHERE ind.pokin_id IN (%s)
	ORDER BY ind.pokin_id, ind.id
	`, strings.Join(placeholders, ","))

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// untuk deduplicate indikator
	indikatorMap := make(map[string]*IndikatorPohon)

	for rows.Next() {

		var (
			indId     string
			pokinId   int
			indikator string
			tgtId     sql.NullString
			tgtVal    sql.NullString
			satuan    sql.NullString
			tahun     sql.NullInt64
		)

		err := rows.Scan(
			&indId,
			&pokinId,
			&indikator,
			&tgtId,
			&tgtVal,
			&satuan,
			&tahun,
		)
		if err != nil {
			return nil, err
		}

		// unique key indikator
		key := fmt.Sprintf("%d-%s", pokinId, indId)

		ind, exists := indikatorMap[key]
		if !exists {

			newInd := IndikatorPohon{
				IdIndikator: indId,
				IdPokin:     strconv.Itoa(pokinId),
				Indikator:   indikator,
				Target:      []TargetIndikator{},
			}

			indikatorMap[key] = &newInd
			result[pokinId] = append(result[pokinId], newInd)

			ind = &result[pokinId][len(result[pokinId])-1]
		}

		// tambah target jika ada
		if tgtId.Valid {

			target := TargetIndikator{
				IdTarget:    tgtId.String,
				IndikatorId: indId,
				Target:      tgtVal.String,
				Satuan:      satuan.String,
			}

			if tahun.Valid {
				target.Tahun = int(tahun.Int64)
			}

			ind.Target = append(ind.Target, target)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return result, nil
}

func laporanHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed, pakai GET", http.StatusMethodNotAllowed)
		return
	}

	namaTaggingStr := r.URL.Query().Get("nama_tagging")
	if namaTaggingStr == "" {
		http.Error(w, "params nama_tagging is required, misal: ?nama_tagging=tagAbc", http.StatusBadRequest)
		return
	}

	tahunStr := r.URL.Query().Get("tahun")
	if tahunStr == "" {
		http.Error(w, "params tahun is required, misal: ?tahun=123", http.StatusBadRequest)
		return
	}

	tahun, err := strconv.Atoi(tahunStr)
	if err != nil {
		http.Error(w, "invalid tahun", http.StatusBadRequest)
		return
	}
	tag := namaTaggingStr

	log.Println("ONLY FIND FROM POKIN OPERASIONAL")

	var query string

	switch tag {
	case "RB":
		query = `
        SELECT
            pokin.id,
            pokin.nama_pohon,
            pokin.tahun,
            pokin.jenis_pohon,
            pokin.kode_opd,
            opd.nama_opd,
            tag.keterangan_tagging,
            pokin.status,
            rb.id,
            rb.kegiatan_utama,
	    '-',
	    '-',
            pokin.keterangan
        FROM tb_pohon_kinerja pokin
        JOIN tb_operasional_daerah opd ON opd.kode_opd = pokin.kode_opd
        JOIN tb_tagging_pokin tag ON tag.id_pokin = pokin.id
            AND pokin.tahun = ?
            AND pokin.kode_opd != ""
            AND pokin.status IN ("pokin dari pemda", "")
        JOIN tb_keterangan_tagging_program_unggulan prung ON prung.id_tagging = tag.id
        JOIN datamaster_rb rb ON prung.kode_program_unggulan = rb.id
        WHERE tag.nama_tagging = ?
	AND pokin.level_pohon = 6
    `
	default:
		query = `
        SELECT
            pokin.id,
            pokin.nama_pohon,
            pokin.tahun,
            pokin.jenis_pohon,
            pokin.kode_opd,
            opd.nama_opd,
            tag.keterangan_tagging,
            pokin.status,
            prog.id as id_program_unggulan,
            prog.kode_program_unggulan,
            prog.nama_tagging,
	    prog.keterangan_program_unggulan,
            pokin.keterangan
        FROM tb_pohon_kinerja pokin
        JOIN tb_operasional_daerah opd ON opd.kode_opd = pokin.kode_opd
        JOIN tb_tagging_pokin tag ON tag.id_pokin = pokin.id
            AND pokin.tahun = ?
            AND pokin.kode_opd != ""
            AND pokin.status IN ("pokin dari pemda", "")
        JOIN tb_keterangan_tagging_program_unggulan prung ON prung.id_tagging = tag.id
        JOIN tb_program_unggulan prog ON prung.kode_program_unggulan = prog.kode_program_unggulan
        WHERE tag.nama_tagging = ?
	AND pokin.level_pohon = 6
    `
	}

	rows, err := db.Query(query, tahun, tag)
	if err != nil {
		http.Error(w, "query error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	// List Pokin
	var reqPelaksana []IdPokinsJenisPohon
	var listPokin []Pokin
	for rows.Next() {
		var (
			idPohon             int
			namaPohon           sql.NullString
			tahun               sql.NullInt64
			jenisPohon          sql.NullString
			kodeOpd             sql.NullString
			namaOpd             sql.NullString
			keteranganTagging   sql.NullString
			status              sql.NullString
			puId                sql.NullInt64
			kodeProgramUnggulan sql.NullString
			namaProgramUnggulan sql.NullString
			rencanaImplementasi sql.NullString
			keterangan          sql.NullString
		)

		if err := rows.Scan(&idPohon, &namaPohon, &tahun, &jenisPohon, &kodeOpd, &namaOpd, &keteranganTagging, &status, &puId, &kodeProgramUnggulan, &namaProgramUnggulan, &rencanaImplementasi, &keterangan); err != nil {
			http.Error(w, "scan error: "+err.Error(), http.StatusInternalServerError)
			return
		}

		strJenisPohon := toStr(jenisPohon)

		var idProgramUnggulan int
		if puId.Valid {
			idProgramUnggulan = int(puId.Int64)
		}

		po := Pokin{
			IdProgramUnggulan:   idProgramUnggulan,
			KodeProgramUnggulan: toStr(kodeProgramUnggulan),
			NamaProgramUnggulan: toStr(namaProgramUnggulan),
			IdPohon:             idPohon,
			NamaPohon:           toStr(namaPohon),
			Tahun:               Tahun(tahunToInt(tahun)),
			JenisPohon:          JenisPohon(strJenisPohon),
			KodeOpd:             toStr(kodeOpd),
			NamaOpd:             toStr(namaOpd),
			RencanaImplementasi: toStr(rencanaImplementasi),
			KeteranganTagging:   toStr(keteranganTagging),
			Status:              toStr(status),
			Keterangan:          toStr(keterangan),
		}

		// untuk req pelaksana
		reqPelaksana = append(reqPelaksana, IdPokinsJenisPohon{
			idPokin:    idPohon,
			jenisPohon: strJenisPohon,
		})

		listPokin = append(listPokin, po)
	}
	pelaksanas, err := getRencanaKinerjaByIdPokins(reqPelaksana, tahun)
	if err != nil {
		log.Printf("[ERROR] Get Rekin Pokin error: %v", err)
		return
	}
	for i := range listPokin {
		listPokin[i].Pelaksanas = pelaksanas[listPokin[i].IdPohon]
	}

	idPokins := make([]int, len(reqPelaksana))
	for i, r := range reqPelaksana {
		idPokins[i] = r.idPokin
	}
	indikatorPokins, err := getIndikatorPokinbyIdPokins(idPokins)
	if err != nil {
		log.Printf("[ERROR] Get INDIKATOR Pokin error: %v", err)
		return
	}
	for i := range idPokins {
		listPokin[i].Indikator = indikatorPokins[listPokin[i].IdPohon]
	}

	response := Response{
		Status:  http.StatusOK,
		Message: "Laporan Tagging Pohon Kinerja",
		Data: TagPokin{
			NamaTagging:   tag,
			Tahun:         Tahun(tahun),
			PohonKinerjas: listPokin,
		},
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

func getDetailHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed, pakai GET", http.StatusMethodNotAllowed)
		return
	}

	path := r.URL.Path
	parts := strings.Split(path, "/")

	if len(parts) < 4 {
		http.Error(w, "KODE tidak ditemukan", http.StatusBadRequest)
		return
	}

	// kode program unggulan
	kode := parts[3]

	rows, err := db.Query(`SELECT
                            ket.kode_program_unggulan,
                            pu.nama_tagging,
                            pu.keterangan_program_unggulan,
                            ket.id_tagging,
                            pokin.id,
							pokin.nama_pohon,
							pokin.tahun,
							pokin.jenis_pohon,
							opd.kode_opd,
                            opd.nama_opd,
                            ind.id,
							ind.indikator AS indikator_pokin,
                            tgt.id,
                            tgt.target AS target_indikator_pokin,
                            tgt.satuan AS satuan_target_indikator_pokin,
                            tgt.tahun AS tahun_target
                           FROM tb_keterangan_tagging_program_unggulan ket
                           JOIN tb_program_unggulan pu ON pu.kode_program_unggulan = ket.kode_program_unggulan
                           JOIN tb_tagging_pokin tag ON tag.id = ket.id_tagging
                           LEFT JOIN tb_pohon_kinerja pokin ON pokin.id = tag.id_pokin
						   LEFT JOIN tb_operasional_daerah opd ON opd.kode_opd = pokin.kode_opd
						   LEFT JOIN tb_indikator ind ON ind.pokin_id = pokin.id
                           LEFT JOIN tb_target tgt ON tgt.indikator_id = ind.id
                           WHERE ket.kode_program_unggulan = ?`, kode)
	if err != nil {
		http.Error(w, "query error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	// List Pokin
	// var listPokin []Pokin
	// map[id_pohon]Pokin
	pokinMap := make(map[int]*Pokin)
	for rows.Next() {
		var (
			pok       Pokin
			indId     sql.NullString
			indikator sql.NullString
			tgtId     sql.NullString
			tgtVal    sql.NullString
			satuan    sql.NullString
			tahun     sql.NullInt64
		)

		err := rows.Scan(
			&pok.KodeProgramUnggulan,
			&pok.NamaProgramUnggulan,
			&pok.RencanaImplementasi,
			&pok.IdTagging,
			&pok.IdPohon,
			&pok.NamaPohon,
			&pok.Tahun,
			&pok.JenisPohon,
			&pok.KodeOpd,
			&pok.NamaOpd,
			&indId,
			&indikator,
			&tgtId,
			&tgtVal,
			&satuan,
			&tahun,
		)
		if err != nil {
			http.Error(w, "scan error: "+err.Error(), http.StatusInternalServerError)
			return
		}

		// Ambil pokin atau buat baru
		existing, ok := pokinMap[pok.IdPohon]
		if !ok {
			existing = &Pokin{
				KodeProgramUnggulan: pok.KodeProgramUnggulan,
				NamaProgramUnggulan: pok.NamaProgramUnggulan,
				RencanaImplementasi: pok.RencanaImplementasi,
				IdTagging:           pok.IdTagging,
				IdPohon:             pok.IdPohon,
				NamaPohon:           pok.NamaPohon,
				Tahun:               pok.Tahun,
				JenisPohon:          pok.JenisPohon,
				KodeOpd:             pok.KodeOpd,
				NamaOpd:             pok.NamaOpd,
				Indikator:           []IndikatorPohon{},
			}
			pokinMap[pok.IdPohon] = existing
		}

		// Tambahkan indikator (jika ada)
		if indId.Valid {
			indikatorFound := false
			for i := range existing.Indikator {
				if existing.Indikator[i].IdIndikator == indId.String {
					indikatorFound = true
					// Tambahkan target
					if tgtId.Valid {
						existing.Indikator[i].Target = append(existing.Indikator[i].Target, TargetIndikator{
							IdTarget: tgtId.String,
							Target:   tgtVal.String,
							Satuan:   satuan.String,
							Tahun:    int(tahun.Int64),
						})
					}
					break
				}
			}

			if !indikatorFound {
				newInd := IndikatorPohon{
					IdIndikator: indId.String,
					Indikator:   indikator.String, // atau nama kolom indikator
					Target:      []TargetIndikator{},
				}

				if tgtId.Valid {
					newInd.Target = append(newInd.Target, TargetIndikator{
						IdTarget: tgtId.String,
						Target:   tgtVal.String,
						Satuan:   satuan.String,
						Tahun:    int(tahun.Int64),
					})
				}

				existing.Indikator = append(existing.Indikator, newInd)
			}
		}
	}

	// ubah ke slice
	var listPokin []Pokin
	for _, p := range pokinMap {
		listPokin = append(listPokin, *p)
	}

	response := Response{
		Status:  http.StatusOK,
		Message: "Laporan Tagging Pohon Kinerja",
		Data:    listPokin,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

func getDetailBatchHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed, pakai POST", http.StatusMethodNotAllowed)
		return
	}

	// kode program unggulansss
	var req struct {
		KodeProgramUnggulan []string `json:"kode_program_unggulan" validate:"required,min=1"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("gagal decode body: %v", err), http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	if len(req.KodeProgramUnggulan) == 0 {
		http.Error(w, "kode_program_unggulan wajib diisi dan minimal 1", http.StatusBadRequest)
		return
	}

	// Siapkan query dynamic (WHERE IN (...))
	placeholders := make([]string, len(req.KodeProgramUnggulan))
	args := make([]any, len(req.KodeProgramUnggulan))
	for i, kode := range req.KodeProgramUnggulan {
		placeholders[i] = "?"
		args[i] = kode
	}

	query := fmt.Sprintf(`
        SELECT
            pu.id as id_program_unggulan,
            ket.kode_program_unggulan,
            pu.nama_tagging,
            pu.keterangan_program_unggulan,
            ket.id_tagging,
            pokin.id,
            pokin.nama_pohon,
            pokin.tahun,
            pokin.jenis_pohon,
            opd.kode_opd,
            opd.nama_opd,
            ind.id,
            ind.indikator AS indikator_pokin,
            tgt.id,
            tgt.target AS target_indikator_pokin,
            tgt.satuan AS satuan_target_indikator_pokin,
            tgt.tahun AS tahun_target,
            tp.pegawai_id,
            peg.nama,
            peg.nip,
            rekin.id as rekin_id,
            rekin.nama_rencana_kinerja,
            sub.kode_subkegiatan,
            sub.nama_subkegiatan
        FROM tb_keterangan_tagging_program_unggulan ket
        JOIN tb_program_unggulan pu ON pu.kode_program_unggulan = ket.kode_program_unggulan
        JOIN tb_tagging_pokin tag ON tag.id = ket.id_tagging
        LEFT JOIN tb_pohon_kinerja pokin ON pokin.id = tag.id_pokin
        LEFT JOIN tb_operasional_daerah opd ON opd.kode_opd = pokin.kode_opd
        LEFT JOIN tb_indikator ind ON ind.pokin_id = pokin.id
        LEFT JOIN tb_target tgt ON tgt.indikator_id = ind.id
        LEFT JOIN tb_pelaksana_pokin tp ON tp.pohon_kinerja_id = pokin.id
        LEFT JOIN tb_pegawai peg ON tp.pegawai_id = peg.id
        LEFT JOIN tb_rencana_kinerja rekin ON pokin.id = rekin.id_pohon AND peg.nip = rekin.pegawai_id
        LEFT JOIN tb_rencana_aksi renaksi ON rekin.id = renaksi.rencana_kinerja_id
        LEFT JOIN tb_subkegiatan_terpilih tst ON tst.rekin_id = rekin.id
        LEFT JOIN tb_subkegiatan sub ON tst.subkegiatan_id = sub.id
        WHERE ket.kode_program_unggulan IN (%s)
    `, strings.Join(placeholders, ","))

	rows, err := db.Query(query, args...)
	if err != nil {
		http.Error(w, "query error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	// List Pokin
	// var listPokin []Pokin
	// map[id_pohon]Pokin
	pokinMap := make(map[int]*Pokin)
	// list id rekin -> untuk pagu
	rekinIdSet := make(map[string]struct{})
	for rows.Next() {
		var (
			pok         Pokin
			puId        sql.NullInt64
			indId       sql.NullString
			indikator   sql.NullString
			tgtId       sql.NullString
			tgtVal      sql.NullString
			satuan      sql.NullString
			tahun       sql.NullInt64
			pegawaiId   sql.NullString
			namaPegawai sql.NullString
			nip         sql.NullString
			rekinId     sql.NullString
			rekin       sql.NullString
			kodeSub     sql.NullString
			namaSub     sql.NullString
		)

		err := rows.Scan(
			&puId,
			&pok.KodeProgramUnggulan,
			&pok.NamaProgramUnggulan,
			&pok.RencanaImplementasi,
			&pok.IdTagging,
			&pok.IdPohon,
			&pok.NamaPohon,
			&pok.Tahun,
			&pok.JenisPohon,
			&pok.KodeOpd,
			&pok.NamaOpd,
			&indId,
			&indikator,
			&tgtId,
			&tgtVal,
			&satuan,
			&tahun,
			&pegawaiId,
			&namaPegawai,
			&nip,
			&rekinId,
			&rekin,
			&kodeSub,
			&namaSub,
		)
		if err != nil {
			http.Error(w, "scan error: "+err.Error(), http.StatusInternalServerError)
			return
		}
		var idProgramUnggulan int
		if puId.Valid {
			idProgramUnggulan = int(puId.Int64)
		}

		// Ambil pokin atau buat baru
		existing, ok := pokinMap[pok.IdPohon]
		if !ok {
			existing = &Pokin{
				IdProgramUnggulan:   idProgramUnggulan,
				KodeProgramUnggulan: pok.KodeProgramUnggulan,
				NamaProgramUnggulan: pok.NamaProgramUnggulan,
				RencanaImplementasi: pok.RencanaImplementasi,
				IdTagging:           pok.IdTagging,
				IdPohon:             pok.IdPohon,
				NamaPohon:           pok.NamaPohon,
				Tahun:               pok.Tahun,
				JenisPohon:          pok.JenisPohon,
				KodeOpd:             pok.KodeOpd,
				NamaOpd:             pok.NamaOpd,
				Indikator:           []IndikatorPohon{},
				Pelaksanas:          []PelaksanaPokin{},
			}
			pokinMap[pok.IdPohon] = existing
		}

		if pegawaiId.Valid {
			pelaksana := findPegawaiId(existing, pegawaiId.String)

			if pelaksana == nil {
				existing.Pelaksanas = append(existing.Pelaksanas, PelaksanaPokin{
					IdPelaksana:     pegawaiId.String,
					NamaPelaksana:   namaPegawai.String,
					NIPPelaksana:    nip.String,
					RencanaKinerjas: []RencanaKinerjaAsn{},
				})
				pelaksana = &existing.Pelaksanas[len(existing.Pelaksanas)-1]
			}

			if rekinId.Valid {
				// TAMBAH REKIN ID KE LIST
				rekinIdSet[rekinId.String] = struct{}{}

				rekins := findRekinId(pelaksana, rekinId.String)
				if rekins == nil {
					pelaksana.RencanaKinerjas = append(pelaksana.RencanaKinerjas, RencanaKinerjaAsn{
						IdRekin:         rekinId.String,
						RencanaKinerja:  rekin.String,
						Pagu:            Pagu(0),
						KodeSubkegiatan: kodeSub.String,
						NamaSubkegiatan: namaSub.String,
					})
					rekins = &pelaksana.RencanaKinerjas[len(pelaksana.RencanaKinerjas)-1]
				}
			}
		}

		// Tambahkan indikator (jika ada)
		if indId.Valid {
			ind := findIndikator(existing, indId.String)

			if ind == nil {
				existing.Indikator = append(existing.Indikator, IndikatorPohon{
					IdIndikator: indId.String,
					Indikator:   indikator.String,
					Target:      []TargetIndikator{},
				})
				ind = &existing.Indikator[len(existing.Indikator)-1]
			}
			if tgtVal.Valid {
				addTargetIfNotExists(
					ind,
					tgtId.String,
					tgtVal.String,
					satuan.String,
					int(tahun.Int64),
				)
			}
		}
	}
	// END rows.Next()

	// ADD PAGU TO REKIN
	paguMap := make(map[string]Pagu)
	if len(rekinIdSet) > 0 {

		placeholders := make([]string, 0, len(rekinIdSet))
		argsPagu := make([]any, 0, len(rekinIdSet))

		for id := range rekinIdSet {
			placeholders = append(placeholders, "?")
			argsPagu = append(argsPagu, id)
		}

		queryPagu := fmt.Sprintf(`
        SELECT
            rekin.id,
            SUM(bel.anggaran) AS total_pagu
        FROM tb_rencana_kinerja rekin
        JOIN tb_rencana_aksi renaksi
            ON rekin.id = renaksi.rencana_kinerja_id
        JOIN tb_rincian_belanja bel
            ON renaksi.id = bel.renaksi_id
        WHERE rekin.id IN (%s)
        GROUP BY rekin.id
    `, strings.Join(placeholders, ","))

		rowsPagu, err := db.Query(queryPagu, argsPagu...)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		defer rowsPagu.Close()

		for rowsPagu.Next() {
			var id string
			var total sql.NullInt64

			if err := rowsPagu.Scan(&id, &total); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}

			if total.Valid {
				paguMap[id] = Pagu(total.Int64)
			}
		}
	}
	// END get PAGU
	// ubah ke slice
	var listPokin []Pokin
	for _, p := range pokinMap {
		listPokin = append(listPokin, *p)
		// add pagu to rekins
		for i := range p.Pelaksanas {
			pel := &p.Pelaksanas[i]

			for j := range pel.RencanaKinerjas {
				rekin := &pel.RencanaKinerjas[j]

				if p, ok := paguMap[rekin.IdRekin]; ok {
					rekin.Pagu = p
				}
			}
		}
	}

	response := Response{
		Status:  http.StatusOK,
		Message: "Laporan Tagging Pohon Kinerja",
		Data:    listPokin,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}
func healthCheckHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status":"LAPORAN TAGGING POHON KINERJA UP"}`))
}

func main() {
	log.Print("LAPORAN TAGGING POHON KINERJA")

	initDB()

	http.HandleFunc("/health", healthCheckHandler)
	http.HandleFunc("/laporan/tagging_pokin", laporanHandler)
	http.HandleFunc("/tagging/getDetail/", getDetailHandler)
	http.HandleFunc("/tagging/getDetailBatch", getDetailBatchHandler)

	handler := corsMiddleware(http.DefaultServeMux)
	log.Println("Server running di :8080")

	http.ListenAndServe(":8080", handler)
}

// Middleware CORS
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Untuk development, bisa pakai "*"
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "*")

		// Preflight request (OPTIONS)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// helper convert null to string
func toStr(ns sql.NullString) string {
	if ns.Valid {
		return ns.String
	}
	return ""
}

// convert null int to int
// -1 jika null (dipakai dalam tahun)
func tahunToInt(ni sql.NullInt64) int {
	if ni.Valid {
		return int(ni.Int64)
	}
	return -1
}

// rekinId
func findRekinId(p *PelaksanaPokin, idRekin string) *RencanaKinerjaAsn {
	for i := range p.RencanaKinerjas {
		if p.RencanaKinerjas[i].IdRekin == idRekin {
			return &p.RencanaKinerjas[i]
		}
	}
	return nil
}

// pegawaiId
func findPegawaiId(p *Pokin, idPegawai string) *PelaksanaPokin {
	for i := range p.Pelaksanas {
		if p.Pelaksanas[i].IdPelaksana == idPegawai {
			return &p.Pelaksanas[i]
		}
	}
	return nil
}

// indikator pokin
func findIndikator(p *Pokin, id string) *IndikatorPohon {
	for i := range p.Indikator {
		if p.Indikator[i].IdIndikator == id {
			return &p.Indikator[i]
		}
	}
	return nil
}

// target indikator pokin
func addTargetIfNotExists(ind *IndikatorPohon, id, val, sat string, tahun int) {
	for _, t := range ind.Target {
		if t.IdTarget == id {
			return
		}
	}
	ind.Target = append(ind.Target, TargetIndikator{
		IdTarget: id,
		Target:   val,
		Satuan:   sat,
		Tahun:    tahun,
	})
}
